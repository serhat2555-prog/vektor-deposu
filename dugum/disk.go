package dugum

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/unix"
	"vektordeposu/vektor"
)

const (
	metinBaslik = 16 // id, bayt uzunluğu, IEEE CRC32
	vektorKayit = 8 + vektor.Bayt
)

type konum struct {
	ofset   int64 // başlıktan sonraki ilk bayt
	uzunluk uint32
}

type DiskDepo struct {
	mu          sync.RWMutex // dosyalar, dizin ve yazma hatası
	metin, vekt *os.File
	dizin       map[uint64]konum
	son         int64 // metin.dat sonu
	yazmaHatasi error

	// Tarama boyunca yalnızca eşleme sabit kalır. Kaydet bu kilidi almaz.
	// İki kilit birlikte gerekiyorsa önce eslemeMu alınır.
	eslemeMu sync.RWMutex
	esleme   []byte
}

func AcDiskDepo(klasor string) (*DiskDepo, error) {
	if err := os.MkdirAll(klasor, 0755); err != nil {
		return nil, err
	}
	ac := func(ad string) (*os.File, error) {
		return os.OpenFile(filepath.Join(klasor, ad), os.O_CREATE|os.O_RDWR|os.O_APPEND, 0644)
	}
	m, err := ac("metin.dat")
	if err != nil {
		return nil, err
	}
	v, err := ac("vektor.dat")
	if err != nil {
		return nil, errors.Join(err, m.Close())
	}
	d := &DiskDepo{metin: m, vekt: v, dizin: make(map[uint64]konum)}
	if err := d.kurtar(); err != nil {
		return nil, errors.Join(err, d.Kapat())
	}
	return d, nil
}

// kurtar iki dosyanın aynı sırada tamamlanmış ortak kayıtlarını kabul eder.
// Ortadaki bozulmada sağlam kayıtları silmek yerine açılışı durdurur.
func (d *DiskDepo) kurtar() error {
	m, err := d.metin.Stat()
	if err != nil {
		return err
	}
	v, err := d.vekt.Stat()
	if err != nil {
		return err
	}
	tam := v.Size() / vektorKayit
	if err := d.esle(tam * vektorKayit); err != nil {
		return err
	}

	r := bufio.NewReaderSize(d.metin, 64*1024)
	var baslik [metinBaslik]byte
	var veri []byte
	for i := int64(0); i < tam && m.Size()-d.son >= metinBaslik; i++ {
		if _, err := io.ReadFull(r, baslik[:]); err != nil {
			return err
		}
		id := binary.LittleEndian.Uint64(baslik[:])
		n := binary.LittleEndian.Uint32(baslik[8:])
		crc := binary.LittleEndian.Uint32(baslik[12:])
		bas := d.son + metinBaslik
		if int64(n) > m.Size()-bas {
			break
		}
		if int64(n) > int64(cap(veri)) {
			veri = make([]byte, n)
		}
		veri = veri[:n]
		if _, err := io.ReadFull(r, veri); err != nil {
			return err
		}
		vid := binary.LittleEndian.Uint64(d.esleme[i*vektorKayit:])
		_, tekrar := d.dizin[id]
		if vid != id || tekrar || crc32.ChecksumIEEE(veri) != crc {
			if i+1 < tam && bas+int64(n) < m.Size() {
				return fmt.Errorf("kayıt %d bozuk veya dosyaların ID sırası farklı", i)
			}
			break
		}
		d.dizin[id] = konum{bas, n}
		d.son = bas + int64(n)
	}
	vektorSon := int64(len(d.dizin)) * vektorKayit
	if err := d.esle(vektorSon); err != nil {
		return err
	}
	for _, dosya := range []struct {
		f          *os.File
		boyut, son int64
	}{
		{d.vekt, v.Size(), vektorSon}, {d.metin, m.Size(), d.son},
	} {
		if dosya.boyut != dosya.son {
			if err := dosya.f.Truncate(dosya.son); err != nil {
				return err
			}
		}
		// Çökmeden hemen önce yazılmış ama henüz fsync edilmemiş tam kayıtlar da olabilir.
		if err := dosya.f.Sync(); err != nil {
			return err
		}
	}
	return nil
}

// esle açılışta veya eslemeMu yazma kilidi altındayken çağrılır.
func (d *DiskDepo) esle(boyut int64) error {
	if d.vekt == nil {
		return os.ErrClosed
	}
	if int64(len(d.esleme)) == boyut {
		return nil
	}
	if boyut > int64(math.MaxInt) {
		return errors.New("vektör dosyası adres alanına sığmıyor")
	}
	if d.esleme != nil {
		if err := unix.Munmap(d.esleme); err != nil {
			return err
		}
		d.esleme = nil
	}
	if boyut == 0 {
		return nil
	}
	var err error
	d.esleme, err = unix.Mmap(int(d.vekt.Fd()), 0, int(boyut), unix.PROT_READ, unix.MAP_SHARED)
	return err
}

func ekleVeEsitle(f *os.File, kayit []byte) error {
	if _, err := f.Write(kayit); err != nil {
		return err
	}
	return f.Sync()
}

func (d *DiskDepo) Kaydet(id uint64, metin string, v []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.metin == nil {
		return os.ErrClosed
	}
	if _, ok := d.dizin[id]; ok {
		return nil
	}
	// Yarım yazının üzerine yeni kayıt eklemek kurtarmayı imkânsız kılar.
	if d.yazmaHatasi != nil {
		return d.yazmaHatasi
	}
	if len(v) != vektor.Bayt {
		return vektor.ErrBoyut
	}
	if uint64(len(metin)) > math.MaxUint32 {
		return errors.New("metin çok uzun")
	}

	m := make([]byte, metinBaslik+len(metin))
	binary.LittleEndian.PutUint64(m, id)
	binary.LittleEndian.PutUint32(m[8:], uint32(len(metin)))
	copy(m[metinBaslik:], metin)
	binary.LittleEndian.PutUint32(m[12:], crc32.ChecksumIEEE(m[metinBaslik:]))
	var b [vektorKayit]byte
	binary.LittleEndian.PutUint64(b[:], id)
	copy(b[8:], v)

	if err := ekleVeEsitle(d.metin, m); err != nil {
		d.yazmaHatasi = err
		return err
	}
	if err := ekleVeEsitle(d.vekt, b[:]); err != nil {
		d.yazmaHatasi = err
		return err
	}
	d.dizin[id] = konum{d.son + metinBaslik, uint32(len(metin))}
	d.son += int64(len(m))
	return nil
}

func (d *DiskDepo) Getir(id uint64) (string, bool, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.metin == nil {
		return "", false, os.ErrClosed
	}
	p, ok := d.dizin[id]
	if !ok {
		return "", false, nil
	}
	b := make([]byte, p.uzunluk)
	if _, err := d.metin.ReadAt(b, p.ofset); err != nil {
		return "", false, err
	}
	return string(b), true, nil
}

func (d *DiskDepo) Ara(sorgu []float32, k int) ([]vektor.Sonuc, error) {
	if len(sorgu) != vektor.Boyut {
		return nil, vektor.ErrBoyut
	}
	if k <= 0 {
		return nil, nil
	}

	// Yalnızca yeni kayıt varsa eşlemeyi yenile. Diğer aramalar aynı
	// eşlemeyi paylaşır. Kapat da sürmekte olan taramaları bekler.
	d.eslemeMu.RLock()
	if len(d.esleme)/vektorKayit != d.Sayi() {
		d.eslemeMu.RUnlock()
		d.eslemeMu.Lock()
		d.mu.RLock()
		err := d.esle(int64(len(d.dizin)) * vektorKayit)
		d.mu.RUnlock()
		d.eslemeMu.Unlock()
		if err != nil {
			return nil, err
		}
		d.eslemeMu.RLock()
	}
	defer d.eslemeMu.RUnlock()
	if d.metin == nil {
		return nil, os.ErrClosed
	}

	// Adayları küçük partilerde ele; her vektör için ayrı bellek ayırma.
	k = min(k, len(d.esleme)/vektorKayit)
	aday := make([]vektor.Sonuc, 0, k+1024)
	var v [vektor.Boyut]float32
	esik := float32(math.Inf(-1))
	for b := d.esleme; len(b) > 0; b = b[vektorKayit:] {
		for i := range v {
			v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[8+i*4:]))
		}
		skor := vektor.IcCarpim(sorgu, v[:])
		if skor < esik {
			continue
		}
		aday = append(aday, vektor.Sonuc{ID: binary.LittleEndian.Uint64(b), Skor: skor})
		if len(aday) == cap(aday) {
			aday = vektor.EnIyiK(aday, k)
			esik = aday[k-1].Skor
		}
	}
	aday = vektor.EnIyiK(aday, k)
	for i := range aday {
		m, ok, err := d.Getir(aday[i].ID)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("ID %d için metin bulunamadı", aday[i].ID)
		}
		aday[i].Metin = m
	}
	return aday, nil
}

func (d *DiskDepo) Sayi() int {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return len(d.dizin)
}

func (d *DiskDepo) Kapat() error {
	d.eslemeMu.Lock()
	defer d.eslemeMu.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.metin == nil {
		return nil
	}
	err := errors.Join(d.esle(0), d.metin.Close(), d.vekt.Close())
	d.metin, d.vekt = nil, nil
	return err
}
