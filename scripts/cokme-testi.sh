#!/usr/bin/env bash
# Ayrı süreçlerde, yalnızca bu testin geçici verisiyle T1, T2 ve T3.
set -euo pipefail
cd "$(dirname "$0")/.."
calisma=$(mktemp -d)
trap 'rm -rf -- "$calisma"' EXIT
mkdir "$calisma/bin"
go build -buildvcs=false -o "$calisma/bin/" ./cmd/{koordinator,dugum,sahte-embedder}
export EMBEDDER="$calisma/bin/sahte-embedder" KOPYA=2 YERLESIM=shard URETICI=""

# TCP yanıtlarını satır satır okuyup eşzamanlı istemcileri yönetmek için
# yalnızca Python 3 standart kütüphanesi kullanılır.
python3 -u - "$calisma" <<'PY'
import json
import os
from pathlib import Path
import random
import signal
import socket
import subprocess
import sys
import time
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack, contextmanager
from threading import Lock

kok = Path(sys.argv[1]).resolve()
dugumler = set(range(1, 6))
adet = 10_000
istemci = 8

def kontrol(kosul, mesaj):
    if not kosul:
        raise RuntimeError(mesaj)

def portlar():
    with ExitStack() as grup:
        soketler = [grup.enter_context(socket.socket()) for _ in range(7)]
        for s in soketler:
            s.bind(("127.0.0.1", 0))
        return [s.getsockname()[1] for s in soketler]

def adres(port):
    return f"127.0.0.1:{port}"

@contextmanager
def baglan():
    with socket.create_connection(("127.0.0.1", tcp), timeout=20) as s, s.makefile("rb") as f:
        def oku(komut=None):
            if komut is not None:
                s.sendall((komut + "\n").encode())
            satir = f.readline()
            kontrol(satir.endswith(b"\n"), "koordinatör bağlantısı kesildi")
            return satir.decode().rstrip("\r\n")
        yield oku

def bekle(canli, toplam, fiziksel=None):
    # STATS sayıları iki saniyelik kalp atışlarıyla güncellenir.
    son = time.monotonic() + 30
    satir = ""
    durum = []
    while time.monotonic() < son:
        kontrol(koord.poll() is None, "koordinatör durdu")
        for i in canli:
            kontrol(surecler[i].poll() is None, f"düğüm {i} beklenmedik şekilde durdu")
        try:
            with baglan() as oku:
                satir = oku("STATS")
                durum = []
                while satir.startswith("DUGUM "):
                    durum.append(satir)
                    satir = oku()
                uyeler = {int(x.split()[1]): x.split() for x in durum}
                aktif = {i for i, u in uyeler.items() if u[3] == "CANLI"}
                sayi = sum(int(u[4]) for u in uyeler.values())
                if (set(uyeler) == dugumler and aktif == canli and satir == f"TOPLAM {toplam}"
                        and (fiziksel is None or sayi == fiziksel)):
                    return durum + [satir]
        except ConnectionRefusedError:
            pass
        time.sleep(0.2)
    raise RuntimeError(f"STATS beklenen duruma gelmedi: {durum}, {satir}")

def baslat(i):
    ad = f"dugum-{i}"
    u = adres(port[i-1])
    surecler[i] = calistir("dugum", "-ad", ad, "-depo", "disk", "-veri", ad,
                           "-koordinator", adres(grpc), "-dinle", u, "-ilan", u)

def oldur(i):
    p = surecler[i]
    kontrol(p.poll() is None, f"düğüm {i} zaten durmuş")
    p.kill()
    kontrol(p.wait(timeout=5) == -signal.SIGKILL, f"düğüm {i} SIGKILL ile durmadı")

def metin(i):
    return f"Kayıt {i} için masal cümlesi."

def paralel(islem, ids):
    with ThreadPoolExecutor(istemci) as havuz:
        return list(havuz.map(islem, [ids[j::istemci] for j in range(istemci)]))

def ekle(hedef=None):
    kilit = Lock()
    hatalar = []
    ok = []
    with (klasor / "ok.txt").open("w") as kayit:
        def islem(ids):
            with baglan() as oku:
                for i in ids:
                    yanit = oku(f"ADD {i} {metin(i)}")
                    with kilit:
                        if yanit != "OK":
                            hatalar.append((i, yanit))
                            continue
                        ok.append(i)
                        print(i, file=kayit)
                        if hedef and len(ok) == 2500:
                            kayit.flush()
                            oldur(hedef)
                            print(f"T3: 2.500 OK sırasında düğüm {hedef} SIGKILL ile durduruldu.")
        paralel(islem, range(1, adet + 1))
    return [int(x) for x in (klasor / "ok.txt").read_text().splitlines()], hatalar

def dogrula(ids):
    def islem(parca):
        with baglan() as oku:
            return [i for i in parca if oku(f"GET {i}") != "TEXT " + metin(i)]
    bozuk = [i for grup in paralel(islem, ids) for i in grup]
    kontrol(not bozuk, f"{len(bozuk)} hatalı GET, ilk ID'ler: {bozuk[:10]}")
    print(f"GET: {len(ids)}/{len(ids)} metin doğru.")

def sorgular(n):
    sonuc = []
    with baglan() as oku:
        for i in range(1, 21):
            baslik = oku(f"ASK 10 {metin(i*431)}")
            kontrol(baslik == f"RESULTS 10 {n}/{n}", f"ASK {i}: {baslik}")
            satirlar = [oku() for _ in range(10)]
            ids = set()
            for satir in satirlar:
                no, skor, yazi = satir.split(" ", 2)
                ids.add(int(no))
                kontrol(1 <= int(no) <= adet and yazi == metin(int(no)), satir)
            kontrol(len(ids) == 10, f"ASK {i}: yinelenen ID")
            sonuc.append(satirlar)
    return sonuc

def t2():
    ids, hatalar = ekle()
    kontrol(len(ids) == adet, f"T1: {len(ids)} OK, ilk hatalar: {hatalar[:3]}")
    stats = bekle(dugumler, adet, 2*adet)
    print(*stats, sep="\n")
    sayilar = [int(x.split()[-1]) for x in stats[:-1]]
    kontrol(all(3200 <= n <= 4800 for n in sayilar), "T1: yük dengesi bozuk")
    print("T1: GECTI (ortalama 4000, izin verilen aralık 3200–4800)")
    once = sorgular(5)
    oldur(3)
    bekle(dugumler - {3}, adet)
    dogrula(ids)
    sonra = sorgular(4)
    fark = [i+1 for i in range(20) if once[i] != sonra[i]]
    kontrol(not fark, f"ASK sonuçları değişti: {fark}")
    print("ASK 10: 20/20 sorguda ID, skor, sıra ve metin aynı.")

def t3():
    hedef = random.choice(sorted(dugumler))
    ids, hatalar = ekle(hedef)
    kontrol(len(ids) > 2500, "arızadan sonra başarılı ADD yok")
    bekle(dugumler - {hedef}, len(ids))
    baslat(hedef)
    bekle(dugumler, len(ids))
    dogrula(ids)
    # Diğer kopya GET hatalarını gizleyebilir. Kurtarılan düğümü tek
    # canlı üye bırakıp katalogdaki bütün sorumlu olduğu ID'leri tekrar oku.
    with (klasor / "koordinator-veri/katalog.log").open() as f:
        yerel = [k["id"] for k in map(json.loads, f) if hedef in k["dugumler"]]
    kontrol(yerel, "kurtarılan düğümde doğrulanacak kayıt yok")
    for i in dugumler - {hedef}:
        oldur(i)
    bekle({hedef}, len(ids))
    print(f"Yalnızca yeniden açılan düğüm {hedef} canlı.")
    dogrula(yerel)
    kontrol(not hatalar, f"{len(hatalar)} başarısız ADD: {hatalar[:3]}")

def calistir(ad, *args):
    p = subprocess.Popen([kok / "bin" / ad, *args], cwd=klasor,
                         env=dict(os.environ, VERI=str(klasor / "koordinator-veri")),
                         stdout=log, stderr=log)
    baslatilan.append(p)
    return p

signal.signal(signal.SIGTERM, lambda *_: sys.exit(143))
basarisiz = False
for ad, test in [("T2", t2), ("T3", t3)]:
    klasor = kok / ad
    klasor.mkdir()
    baslatilan, surecler = [], {}
    with (klasor / "kume.log").open("w") as log:
        try:
            tcp, grpc, *port = portlar()
            koord = calistir("koordinator", "-istemci", adres(tcp), "-kume", adres(grpc))
            for i in sorted(dugumler):
                baslat(i)
            bekle(dugumler, 0)
            test()
            print(f"{ad}: GECTI")
        except Exception as hata:
            basarisiz = True
            print(f"{ad}: KALDI ({hata})")
            print((klasor / "kume.log").read_text()[-800:], file=sys.stderr)
        finally:
            for p in reversed(baslatilan):
                if p.poll() is None:
                    p.terminate()
            for p in baslatilan:
                try:
                    p.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    p.kill()
                    p.wait()
sys.exit(int(basarisiz))
PY
