package dugum

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"vektordeposu/vektor"
)

func testDepo(t *testing.T, klasor string) *DiskDepo {
	t.Helper()
	d, err := AcDiskDepo(klasor)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.Kapat(); err != nil {
			t.Error(err)
		}
	})
	return d
}

func TestDiskKaydet(t *testing.T) {
	klasor := t.TempDir()
	d := testDepo(t, klasor)
	q := make([]float32, vektor.Boyut)
	q[0] = 1
	if s, err := d.Ara(q, 5); err != nil || len(s) != 0 {
		t.Fatal(s, err)
	}
	if err := d.Kaydet(1, "hatalı", nil); !errors.Is(err, vektor.ErrBoyut) {
		t.Fatal(err)
	}
	for i, id := range []uint64{7, 3, 7} {
		if err := d.Kaydet(id, "çığ", vektor.Kodla(q)); err != nil {
			t.Fatal(err)
		}
		if s, err := d.Ara(q, 1); err != nil || len(s) != 1 || s[0].ID != []uint64{7, 3, 3}[i] || s[0].Skor != 1 {
			t.Fatal(s, err)
		}
	}
	if err := d.Kaydet(7, "değişti", make([]byte, vektor.Bayt)); err != nil {
		t.Fatal(err)
	}
	if err := d.Kapat(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Ara(q, 1); !errors.Is(err, os.ErrClosed) {
		t.Fatal(err)
	}
	d = testDepo(t, klasor)
	s, err := d.Ara(q, 10)
	if err != nil || len(s) != 2 || s[0].ID != 3 || s[1].ID != 7 || s[1].Metin != "çığ" || s[1].Skor != 1 {
		t.Fatal(s, err)
	}
	if _, ok, err := d.Getir(99); ok || err != nil {
		t.Fatal(ok, err)
	}
}

func TestDiskKurtarma(t *testing.T) {
	for _, tc := range []struct {
		ad, dosya string
		boyut     int64
	}{
		{"yarım başlık", "metin.dat", 19}, {"yarım metin", "metin.dat", 33},
		{"bozuk CRC", "metin.dat", -1}, {"yalnız metin", "vektor.dat", 1544},
		{"yarım vektör", "vektor.dat", 2000}, {"farklı ID", "vektor.dat", -1},
	} {
		t.Run(tc.ad, func(t *testing.T) {
			klasor := t.TempDir()
			d := testDepo(t, klasor)
			v := make([]byte, vektor.Bayt)
			for _, id := range []uint64{1, 2} {
				if err := d.Kaydet(id, "x", v); err != nil {
					t.Fatal(err)
				}
			}
			if err := d.Kapat(); err != nil {
				t.Fatal(err)
			}
			yol := filepath.Join(klasor, tc.dosya)
			if tc.boyut >= 0 {
				if err := os.Truncate(yol, tc.boyut); err != nil {
					t.Fatal(err)
				}
			} else {
				b, err := os.ReadFile(yol)
				if err != nil {
					t.Fatal(err)
				}
				if tc.dosya == "metin.dat" {
					b[len(b)-1] ^= 1
				} else {
					binary.LittleEndian.PutUint64(b[1544:], 9)
				}
				if err := os.WriteFile(yol, b, 0644); err != nil {
					t.Fatal(err)
				}
			}
			d = testDepo(t, klasor)
			if d.Sayi() != 1 {
				t.Fatal(d.Sayi())
			}
			if err := d.Kaydet(3, "y", v); err != nil {
				t.Fatal(err)
			}
			if err := d.Kapat(); err != nil {
				t.Fatal(err)
			}
			d = testDepo(t, klasor)
			if m, ok, err := d.Getir(3); err != nil || !ok || m != "y" || d.Sayi() != 2 {
				t.Fatal(m, ok, err, d.Sayi())
			}
		})
	}
}

func TestDiskEszamanli(t *testing.T) {
	d := testDepo(t, t.TempDir())
	q := make([]float32, vektor.Boyut)
	v := vektor.Kodla(q)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for i := range 40 {
				if err := d.Kaydet(uint64(i), "test", v); err != nil {
					t.Error(err)
					return
				}
				s, err := d.Ara(q, 5)
				if err != nil || len(s) < min(i+1, 5) {
					t.Error(s, err)
					return
				}
			}
		})
	}
	wg.Wait()
	if d.Sayi() != 40 {
		t.Fatal(d.Sayi())
	}
}
