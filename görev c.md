# Görev C — Düğüm çökme testleri

[Çökme testi betiği](scripts/cokme-testi.sh) T2 ve T3'ü ayrı kümelerde çalıştırır. T2'nin ön koşulu olan T1'i de otomatik denetler. [README'deki dağılım tablosu](README.md#9-görev-c--t1-dağılımı-ve-çökme-testleri) aynı çalıştırmadan alınmıştır.

## Nasıl çalıştırılır?

Proje kökünde aşağıdaki komutu çalıştırın.

```bash
bash scripts/cokme-testi.sh
```

Linux veya WSL, Bash, Go 1.26 ve Python 3 gerekir. Bash programları derler ve geçici çalışma klasörünü yönetir. Betiğin içindeki Python kodu TCP bağlantılarını, eşzamanlı istekleri ve süreçleri yönetir. Python tarafında yalnızca standart kütüphane kullanılır.

Her senaryoda bir koordinatör, beş depolama düğümü ve sahte embedder ayrı süreçlerde çalışır. Test, yalnızca 127.0.0.1 üzerinde boş portlar seçer. İki kopya, disk deposu ve shard yerleşimi kullanır. Ayarlar test sürecine özeldir. Var olan Docker konteynerleri, `.env`, `kume.conf` ve kullanıcı verileri değişmez.

Her senaryo kendi sonucunu `GECTI` veya `KALDI` olarak yazar. T2 başarısız olsa bile T3 yeni bir kümede denenir. İki test de geçerse çıkış kodu 0, bir senaryo başarısız olursa 1 olur. Betik sonunda başlattığı süreçleri kapatır ve geçici dosyaları temizler.

## T1 ve T2 — Bir kopya kaybolunca sorgular değişiyor mu?

1. Sekiz istemci 1–10.000 aralığındaki ID'ler için belirli bir metin gönderir. Örneğin 42 numaralı kaydın metni “Kayıt 42 için masal cümlesi.” olur. Her `OK` yanıtının ID'si geçici `ok.txt` dosyasına yazılır.
2. Betik 10.000 başarılı eklemeyi, STATS toplamını ve 20.000 kopyanın dağılımını doğrular. Düğüm sayaçları kalp atışıyla güncellendiği için beklenen değerleri en fazla 30 saniye bekler.
3. Sabit 20 adet `ASK 10` sorgusu çalışır. Sorgu metinleri 431, 862, …, 8620 numaralı kayıtlardan üretilir. Her yanıtta 10 farklı ID ve doğru metinler aranır.
4. Üçüncü düğüm SIGKILL ile durdurulur. Koordinatör bu düğümü ölü gördükten sonra 10.000 GET yanıtı özgün metinlerle karşılaştırılır.
5. Aynı 20 sorgu tekrar çalışır. Yanıt veren düğüm sayısının 5/5'ten 4/4'e düşmesi beklenir. Sonuçların sırası, ID'leri, skorları ve metinleri birebir aynı kalmalıdır.

## T3 — Yazma sırasında kapanan düğüm kurtarılabiliyor mu?

Yeni bir kümede rastgele bir düğüm seçilir. Sekiz istemci 10.000 kayıt eklerken 2.500. başarı yanıtında seçilen sürece SIGKILL gönderilir. Kalan eklemeler sürer. Yük tamamlanıp koordinatör arızayı algıladığında düğüm aynı kimlik, adres ve veri klasörüyle yeniden başlatılır.

Önce `OK` almış her ID için GET ile metin doğrulanır. Sağlam bir kopya kayıp veriyi gizleyebileceği için betik ikinci bir kontrol yapar. Katalogdan yeniden açılan düğümün sorumlu olduğu ID'leri seçer, diğer dört test düğümünü kapatır ve aynı kayıtları tekrar okur. Böylece cevapların gerçekten kurtarılan düğümden geldiği doğrulanır. Betik ayrıca bu beş düğümlü senaryoda başarısız ADD varsa sayısını ve örnek hataları bildirir.

## Yerel çalıştırma sonucu

| Kontrol | Gözlenen sonuç |
|---|---|
| T1 dağılımı | 4.014, 4.012, 3.994, 3.982 ve 3.998 kopya. En büyük sapma %0,45. Geçti. |
| T2 GET | 10.000/10.000 doğru metin |
| T2 ASK | 20/20 aynı sıralı sonuç listesi |
| T3 rastgele seçim | 2. düğüm 2.500. OK yanıtında durduruldu |
| T3 yeniden katılım sonrası GET | 10.000/10.000 doğru metin |
| T3 yalnızca kurtarılan düğüm açıkken GET | 1.026/1.026 doğru metin |

```text
T1: GECTI (ortalama 4000, izin verilen aralık 3200–4800)
GET: 10000/10000 metin doğru.
ASK 10: 20/20 sorguda ID, skor, sıra ve metin aynı.
T2: GECTI
T3: 2.500 OK sırasında düğüm 2 SIGKILL ile durduruldu.
GET: 10000/10000 metin doğru.
Yalnızca yeniden açılan düğüm 2 canlı.
GET: 1026/1026 metin doğru.
T3: GECTI
```

T3'te düğüm ve o düğümdeki kayıt sayısı her çalıştırmada değişebilir. Bu deneme tek bilgisayarda yerel TCP üzerinden yapıldı. T2 karşılaştırması betiğin sabit sorgularına dayanır. Öğretim ekibinin referans sonuçlarıyla değerlendirme ve en az dört fiziksel makinedeki T6 laboratuvar demosu ayrı aşamalardır.
