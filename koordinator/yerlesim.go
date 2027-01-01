package koordinator

import (
	"context" // Context
	"errors"
	"slices"
	"time"

	"google.golang.org/grpc"

	"vektordeposu/kumepb"
	"vektordeposu/vektor" // Sonuc
)

// Yerlesim, kayıtların hangi düğümlerde saklanacağına karar veren ve kayıtları
// o düğümlerden geri toplayan katmandır. İstemci sunucusu (sunucu.go) yalnızca
// bu arayüzü kullanmaktadır; kume.conf'taki YERLESIM değeriyle seçilmektedir:
//
//	YERLESIM=basit   BasitYerlesim (basit_yerlesim.go): hazır, geçici
//	YERLESIM=shard   ShardYerlesim (aşağıda): kalıcı ve çok kopyalı
type Yerlesim interface {
	// Ekle, kaydı R düğüme yazmaktadır. nil döndüyse kayıt R düğümde fsync ile
	// yazılmış ve katalog da diske fsync ile yazılmıştır ("OK bir sözdür").
	// Hatalar: ErrVar, ErrYetersizKopya.
	Ekle(ctx context.Context, id uint64, metin string, v []byte) error

	// Getir, kaydın metnini kopyaların bulunduğu düğümlerden okumaktadır.
	// Hatalar: ErrBulunamadi (katalogda yok), ErrErisilemez (bütün kopyalar ölü).
	Getir(ctx context.Context, id uint64) (string, error)

	// Sor, soru vektörüne en yakın k kaydı bulmaktadır. cevapVeren/sorgulanan,
	// istemciye "RESULTS n 4/5" biçiminde bildirilmektedir.
	Sor(ctx context.Context, v []byte, k int) (sonuclar []vektor.Sonuc, cevapVeren, sorgulanan int, err error)

	// Toplam, katalogdaki kayıt sayısıdır (STATS çıktısının TOPLAM satırı).
	Toplam() int
}

var (
	ErrVar           = errors.New("VAR")
	ErrYetersizKopya = errors.New("YETERSIZ_KOPYA")
	ErrBulunamadi    = errors.New("NOT_FOUND")
	ErrErisilemez    = errors.New("ERISILEMEZ")
	ErrYapilmadi     = errors.New("henüz yazılmadı")
)

const shardSayisi = 4096

type ShardYerlesim struct {
	kume     *Kume
	kopya    int
	kayitlar *katalog
}

func YeniShardYerlesim(kume *Kume, kopya int, veri string) (*ShardYerlesim, error) {
	if kopya < 1 {
		return nil, ErrGecersiz
	}
	kat, err := katalogAc(veri)
	if err != nil {
		return nil, err
	}
	return &ShardYerlesim{kume: kume, kopya: kopya, kayitlar: kat}, nil
}

func (y *ShardYerlesim) Kapat() error { return y.kayitlar.kapat() }
func (y *ShardYerlesim) Toplam() int  { return y.kayitlar.toplam() }

// SplitMix64'ün karıştırma adımı, düzenli aralıklı id'leri de dağıtır.
func shard(id uint64) uint64 {
	id = (id ^ (id >> 30)) * 0xbf58476d1ce4e5b9
	id = (id ^ (id >> 27)) * 0x94d049bb133111eb
	return (id ^ (id >> 31)) % shardSayisi
}

// Yük eşitse ilk kalıcı atama önceliklidir. Halka kalan canlı üyelerle tamamlanır.
func (y *ShardYerlesim) adaylar(id uint64) []uint32 {
	uyeler := y.kume.CanliUyeler()
	var liste []uint32
	for _, no := range y.kayitlar.shardUyeleri(shard(id)) {
		if slices.ContainsFunc(uyeler, func(u Uye) bool { return u.ID == no }) {
			liste = append(liste, no)
		}
	}
	for i := range uyeler {
		no := uyeler[(int(shard(id))+i)%len(uyeler)].ID
		if !slices.Contains(liste, no) {
			liste = append(liste, no)
		}
	}
	return liste
}

func (y *ShardYerlesim) Ekle(ctx context.Context, id uint64, metin string, v []byte) error {
	aday := y.adaylar(id)
	if err := y.kayitlar.ayir(id, aday, y.kopya); err != nil {
		return err
	}
	defer y.kayitlar.birak(id)

	istek := &kumepb.KaydetIstek{Id: id, Metin: metin, Vektor: v}
	onay := make([]uint32, 0, y.kopya)
	for len(onay) < y.kopya {
		eksik := y.kopya - len(onay)
		if len(aday) < eksik || ctx.Err() != nil {
			return ErrYetersizKopya
		}
		cevap := make(chan uint32, eksik)
		for _, no := range aday[:eksik] {
			go func() {
				sure, iptal := context.WithTimeout(ctx, 3*time.Second)
				defer iptal()
				c, err := y.kume.Istemci(no)
				if err == nil {
					_, err = c.Kaydet(sure, istek)
				}
				if err != nil {
					cevap <- 0
					return
				}
				cevap <- no
			}()
		}
		aday = aday[eksik:]
		for range eksik {
			if no := <-cevap; no != 0 {
				onay = append(onay, no)
			}
		}
	}
	slices.Sort(onay)
	return y.kayitlar.onayla(id, onay)
}

func (y *ShardYerlesim) Getir(ctx context.Context, id uint64) (string, error) {
	kopyalar := y.kayitlar.bul(id)
	if len(kopyalar) == 0 {
		return "", ErrBulunamadi
	}
	// Sıralarken üyelik durumunu bir kere oku. İki deneme arasında değişebilir.
	var canli, olu []uint32
	for _, no := range kopyalar {
		if u, ok := y.kume.Uye(no); ok && u.Canli {
			canli = append(canli, no)
		} else {
			olu = append(olu, no)
		}
	}
	for _, no := range append(canli, olu...) {
		c, err := y.kume.Istemci(no)
		if err != nil {
			continue
		}
		sure, iptal := context.WithTimeout(ctx, time.Second)
		g, err := c.Getir(sure, &kumepb.GetirIstek{Id: id})
		iptal()
		if err == nil && g.Bulundu {
			return g.Metin, nil
		}
	}
	return "", ErrErisilemez
}

// Bir düğümün tüm sayfaları aynı iki saniyeyi paylaşır. Olağan durumda tek RPC yeter.
func (y *ShardYerlesim) dugumeSor(ctx context.Context, no uint32, v []byte, k int) ([]vektor.Sonuc, error) {
	c, err := y.kume.Istemci(no)
	if err != nil {
		return nil, err
	}
	var liste []vektor.Sonuc
	for atla := 0; len(liste) < k; atla += k {
		// Yeniden katılan üye CANLI olsa da eski bağlantı geri çekilme
		// süresinde olabilir. Yeniden bağlanmayı aynı süre sınırında bekle.
		a, err := c.Ara(ctx, &kumepb.AraIstek{Vektor: v, K: uint32(k), Atla: uint32(atla)}, grpc.WaitForReady(true))
		if err != nil {
			return nil, err
		}
		for _, x := range a.Sonuclar {
			// Yarım kalan ADD ya da zaman aşımına uğramış bir kopya olmasın.
			if slices.Contains(y.kayitlar.bul(x.Id), no) {
				liste = append(liste, vektor.Sonuc{ID: x.Id, Skor: x.Skor, Metin: x.Metin})
			}
		}
		if len(a.Sonuclar) < k {
			break
		}
	}
	return liste, nil
}

func (y *ShardYerlesim) Sor(ctx context.Context, v []byte, k int) ([]vektor.Sonuc, int, int, error) {
	if k < 1 || k > 100 {
		return nil, 0, 0, ErrGecersiz
	}
	uyeler := y.kume.CanliUyeler()
	sure, iptal := context.WithTimeout(ctx, 2*time.Second)
	defer iptal()
	type yanit struct {
		liste []vektor.Sonuc
		err   error
	}
	cevap := make(chan yanit, len(uyeler))
	for _, u := range uyeler {
		go func() {
			s, err := y.dugumeSor(sure, u.ID, v, k)
			cevap <- yanit{s, err}
		}()
	}
	sayi := 0
	gorulen := map[uint64]bool{}
	var sonuclar []vektor.Sonuc
	for range uyeler {
		a := <-cevap
		if a.err != nil {
			continue
		}
		sayi++
		for _, s := range a.liste {
			if !gorulen[s.ID] {
				gorulen[s.ID] = true
				sonuclar = append(sonuclar, s)
			}
		}
	}
	return vektor.EnIyiK(sonuclar, k), sayi, len(uyeler), nil
}
