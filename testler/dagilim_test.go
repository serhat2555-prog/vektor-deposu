package testler

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestT2(t *testing.T) {
	k := yeni(t, 5, 2)
	k.ac()
	k.dagilimVeCokme()
}

// Laboratuvarda yalnız açıkça seçilen boş küme yüklenir. Bir düğümü
// kendi bilgisayarında durdurmak operatörün sorumluluğundadır.
func TestT6(t *testing.T) {
	adres := os.Getenv("T6_ADRES")
	if adres == "" || os.Getenv("TEST_BIN") == "" {
		t.Skip("T6_ADRES ve test betiği gerekli")
	}
	k := &kume{t: t, tcp: adres}
	k.dagilimVeCokme()
}

func (k *kume) dagilimVeCokme() {
	t := k.t
	if s := k.bekle(5, -1); len(s) != 6 || s[5] != "TOPLAM 0" {
		t.Fatal("beş düğümlü boş küme gerekli", s)
	}
	k.yuk("ADD", 10000, nil)
	stats := k.bekle(5, 20000)
	t.Log("\n" + strings.Join(stats, "\n"))
	if stats[5] != "TOPLAM 10000" {
		t.Fatal(stats)
	}
	for _, s := range stats[:5] {
		adet, err := strconv.Atoi(strings.Fields(s)[4])
		if err != nil || adet != 10000*2/5 {
			t.Fatal("T1 için her düğümde 4000 kayıt bekleniyor", s)
		}
	}
	t.Log("T1 GECTI")
	once := k.sorular(5)
	if k.dizin == "" {
		t.Log("T6: Şimdi bir depolama düğümünü kill -9 ile durdurun. En çok 3 dakika bekleniyor.")
	} else {
		k.durdur(3, true)
	}
	k.bekle(4, -1)
	k.yuk("GET", 10000, nil)
	if !slices.Equal(once, k.sorular(4)) {
		t.Fatal("ASK sırası, skoru veya metni değişti")
	}
	t.Log("10.000 GET ve 20 ASK 10 aynı")
}

func TestM4(t *testing.T) {
	for _, n := range []int{1, 3, 5} {
		t.Run(fmt.Sprintf("dugum-%d", n), func(t *testing.T) { aramaSuresi(t, n, 100_000) })
	}
}
