package koordinator

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"

	"vektordeposu/dugum"
	"vektordeposu/kumepb"
	"vektordeposu/vektor"
)

// Gerçek gRPC sunucuları, işletim sisteminden port almayan bellek bağlantıları.
func denemeKumesi(t *testing.T, n, r int) (*ShardYerlesim, []*dugum.BellekDepo) {
	k := &Kume{uyeler: map[uint32]*uyeKaydi{}, baglanti: map[string]*grpc.ClientConn{}}
	depolar := make([]*dugum.BellekDepo, n+1)
	for i := 1; i <= n; i++ {
		adres := fmt.Sprintf("passthrough:///dugum-%d", i)
		k.uyeler[uint32(i)] = &uyeKaydi{Uye: Uye{ID: uint32(i), Canli: true, Adres: adres}}
		ln := bufconn.Listen(1 << 20)
		g := grpc.NewServer()
		depolar[i] = dugum.YeniBellekDepo()
		kumepb.RegisterDugumServer(g, &dugum.Sunucu{Depo: depolar[i]})
		go g.Serve(ln)
		opts := slices.Clone(dugum.BaglantiAyarlari)
		opts = append(opts, grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return ln.DialContext(ctx) }))
		conn, err := grpc.NewClient(adres, opts...)
		if err != nil {
			t.Fatal(err)
		}
		k.baglanti[adres] = conn
		t.Cleanup(func() { conn.Close(); g.Stop(); ln.Close() })
	}
	y, err := YeniShardYerlesim(k, r, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { y.Kapat() })
	return y, depolar
}

func TestYedekVeTekillik(t *testing.T) {
	y, d := denemeKumesi(t, 3, 2)
	ctx := context.Background()
	v := make([]byte, vektor.Bayt)
	// id=0 için ilk iki aday 1 ve 2. Üyelik henüz kopmayı görmedi.
	kapat := func(id uint32) { y.kume.baglanti[y.kume.uyeler[id].Adres].Close() }
	kapat(1)
	var wg sync.WaitGroup
	var basari atomic.Int32
	for range 16 {
		wg.Go(func() {
			err := y.Ekle(ctx, 0, "ilk", v)
			if err == nil {
				basari.Add(1)
			} else if !errors.Is(err, ErrVar) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if basari.Load() != 1 || y.Toplam() != 1 || d[2].Sayi() != 1 || d[3].Sayi() != 1 {
		t.Fatal("yanlış kopya veya onay sayısı")
	}
	if y.kayitlar.yuk[1] != 0 || y.kayitlar.yuk[2] != 1 || y.kayitlar.yuk[3] != 1 {
		t.Fatal("yedek düğümün yükü yanlış", y.kayitlar.yuk)
	}
	kapat(2)
	if m, err := y.Getir(ctx, 0); m != "ilk" || err != nil {
		t.Fatal(m, err)
	}
	if err := y.Ekle(ctx, 42, "yarım", v); !errors.Is(err, ErrYetersizKopya) {
		t.Fatal(err)
	}
	if _, err := y.Getir(ctx, 42); !errors.Is(err, ErrBulunamadi) {
		t.Fatal(err)
	}
	if y.kayitlar.yuk[1] != 0 || y.kayitlar.yuk[2] != 1 || y.kayitlar.yuk[3] != 1 {
		t.Fatal("başarısız ADD yer ayırmaya devam ediyor", y.kayitlar.yuk)
	}
	kapat(3)
	if _, err := y.Getir(ctx, 0); !errors.Is(err, ErrErisilemez) {
		t.Fatal(err)
	}
}

func TestKatalogDisiAdaylar(t *testing.T) {
	y, d := denemeKumesi(t, 2, 2)
	v := make([]byte, vektor.Bayt)
	ctx := context.Background()
	for _, depo := range d[1:] {
		for id := range uint64(4) {
			if err := depo.Kaydet(id, "yarım", v); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, id := range []uint64{9, 7, 8} {
		if err := y.Ekle(ctx, id, "tam", v); err != nil {
			t.Fatal(err)
		}
	}
	s, a, b, err := y.Sor(ctx, v, 2)
	if err != nil || a != 2 || b != 2 || len(s) != 2 || s[0].ID != 7 || s[1].ID != 8 {
		t.Fatal(s, a, b, err)
	}
}

func TestDagilim(t *testing.T) {
	for n := 3; n <= 8; n++ {
		t.Run(fmt.Sprintf("%d-dugum", n), func(t *testing.T) {
			y, _ := denemeKumesi(t, n, 2)
			// Düzensiz ulaşan ADD'ler için önce sekiz yer ayır, sonra ters
			// sırada tamamla. Burada yalnızca yerleşimi sınamak için disk G/Ç yok.
			k := y.kayitlar
			for bas := range uint64(10000 / 8) {
				var grup [8]uint64
				for i := range grup {
					id := (bas*8 + uint64(i)) * 4096
					grup[i] = id
					if err := k.ayir(id, y.adaylar(id), 2); err != nil {
						t.Fatal(err)
					}
				}
				for i := len(grup) - 1; i >= 0; i-- {
					id := grup[i]
					k.yayinla(id, k.bekleyen[id])
				}
			}
			sayi := make([]int, n)
			for _, kopyalar := range k.kayit {
				if len(kopyalar) != 2 || kopyalar[0] == kopyalar[1] {
					t.Fatal(kopyalar)
				}
				for _, no := range kopyalar {
					sayi[no-1]++
				}
			}
			if k.toplam() != 10000 || slices.Max(sayi)-slices.Min(sayi) > 1 {
				t.Fatal(sayi)
			}
		})
	}
}
