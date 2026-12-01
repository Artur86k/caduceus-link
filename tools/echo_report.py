"""Reads a diagnostic recording of the Caduceus Link app and says how the app's own voice came back
into the microphone: how late, how loud, and how much of it a linear adaptive filter could remove.

usage: echo_report.py RECORDING        a folder, or the .zip the app shares
       echo_report.py --selftest FOLDER   makes an artificial echo from a recording and checks the answer

Needs numpy. Everything is worked out on the microphone's own time axis, 16000 samples a second.
"""
import io
import os
import sys
import wave
import zipfile

import numpy as np

RATE = 16000
sys.stdout.reconfigure(encoding="utf-8", errors="replace")


def load(path):
    """Returns the files of a recording as {name: bytes}, with the two sounds as raw samples."""
    files = {}
    if os.path.isdir(path):
        for n in os.listdir(path):
            files[n] = open(os.path.join(path, n), "rb").read()
    else:
        with zipfile.ZipFile(path) as z:
            for n in z.namelist():
                files[n] = z.read(n)
    for name in ("mic", "played"):
        if name + ".wav" in files:
            with wave.open(io.BytesIO(files.pop(name + ".wav"))) as w:
                files[name + ".pcm"] = w.readframes(w.getnframes())
    return files


def band(x):
    """Keeps 300 to 3400 Hz, where speech is and where room rumble is not."""
    X = np.fft.rfft(x)
    f = np.fft.rfftfreq(len(x), 1 / RATE)
    X[(f < 300) | (f > 3400)] = 0
    return np.fft.irfft(X, len(x))


def resample(x, rate):
    if rate == RATE or len(x) == 0:
        return x
    n = int(len(x) * RATE / rate)
    return np.interp(np.arange(n) * rate / RATE, np.arange(len(x)), x)


def db(x):
    return 10 * np.log10(max(x, 1e-12))


def runs_of(files):
    """Pieces handed to the loudspeaker, joined into runs. A run is sound played without a break:
    the phone takes the first pieces faster than it plays them, and plays them one after another
    from the moment the first one arrived."""
    runs = []
    for l in files.get("played.idx", b"").decode().splitlines():
        ns, off, n, rate = (int(v) for v in l.split())
        if runs and ns - runs[-1]["last"] < 250e6 and runs[-1]["rate"] == rate:
            runs[-1]["n"] += n
        else:
            runs.append({"ns": ns, "off": off, "n": n, "rate": rate})
        runs[-1]["last"] = ns
    return runs


def report(files, quiet=False):
    say = (lambda *a: None) if quiet else print
    mic = np.frombuffer(files["mic.pcm"], dtype="<i2").astype(float)
    played = np.frombuffer(files.get("played.pcm", b""), dtype="<i2").astype(float)

    # the microphone's clock: bytes delivered against nanoseconds, as a straight line
    rows = [l.split() for l in files["mic.idx"].decode().splitlines() if l.strip()]
    b = np.array([int(r[0]) for r in rows]) / 2.0
    t = np.array([int(r[1]) for r in rows], dtype=float)
    slope, start = np.polyfit(b, t, 1) if len(b) > 1 else (1e9 / RATE, t[0])
    muted = [(int(r[0]) // 2, r[2] == "1") for r in rows]

    def at(ns):  # which microphone sample was being taken at this moment
        return (ns - start) / slope

    say(files.get("info.txt", b"").decode(errors="replace").split("\n\n")[0])
    say()
    say("microphone: %.1f s, clock %.1f samples a second, level %.0f, loudest %.0f of 32768" % (
        len(mic) / RATE, 1e9 / slope, np.sqrt((mic ** 2).mean()) if len(mic) else 0, np.abs(mic).max() if len(mic) else 0))
    closed = sum(1 for _, m in muted if m)
    if closed:
        say("the app was not listening for about %.0f s of that (microphone closed while speaking)" % (closed * 0.5))

    runs = runs_of(files)
    if not runs:
        say("\nNothing was handed to the loudspeaker as sound. With the phone's own voice the app has no")
        say("samples of what is said, so the delay cannot be measured from this recording.")
    results = []
    for k, r in enumerate(runs):
        ref = resample(played[r["off"] // 2:(r["off"] + r["n"]) // 2], r["rate"])
        if len(ref) < RATE or np.sqrt((ref ** 2).mean()) < 30:
            continue  # shorter than a second, or only the silence between sentences
        first = int(at(r["ns"]))
        reach = int(1.5 * RATE)  # look for the echo up to a second and a half late
        seg = mic[max(first, 0):first + len(ref) + reach]
        if len(seg) < len(ref):
            continue
        refb, segb = band(ref), band(seg)
        # how well the played sound, moved later by each delay, matches the microphone
        n = 1 << int(np.ceil(np.log2(len(segb) + len(refb))))
        corr = np.fft.irfft(np.fft.rfft(segb, n) * np.conj(np.fft.rfft(refb, n)), n)[:reach]
        lag = int(np.argmax(np.abs(corr)))
        got = segb[lag:lag + len(refb)]
        peak = abs(corr[lag]) / (np.linalg.norm(refb) * np.linalg.norm(got) + 1e-9)
        # how much of the microphone sound is explained by the played sound, frequency by frequency
        m = min(len(got), len(refb))
        win, hop = 4096, 1024  # long enough to hold the reflections of a room or a car
        Sxx = Syy = Sxy = 0
        w = np.hanning(win)
        for i in range(0, m - win, hop):
            X, Y = np.fft.rfft(refb[i:i + win] * w), np.fft.rfft(got[i:i + win] * w)
            Sxx, Syy, Sxy = Sxx + np.abs(X) ** 2, Syy + np.abs(Y) ** 2, Sxy + Y * np.conj(X)
        f = np.fft.rfftfreq(win, 1 / RATE)
        keep = (f >= 300) & (f <= 3400)
        left = (Syy - np.abs(Sxy) ** 2 / (Sxx + 1e-9))[keep].sum()  # what a perfect linear filter would leave
        removable = db(Syy[keep].sum() / max(left, 1e-9))
        back = db((got ** 2).mean() / ((refb ** 2).mean() + 1e-9))
        quiet_before = segb[:max(lag - 800, 1600)] if lag > 2400 else segb[:1600]
        results.append({"at": (r["ns"] - start) / 1e9, "len": len(ref) / RATE, "delay": lag * 1000.0 / RATE, "match": peak, "back": back, "removable": removable})
        say("\nrun %d: %.1f s of speech, handed over %.1f s into the recording" % (k + 1, len(ref) / RATE, (r["ns"] - start) / 1e9))
        if peak < 0.05:
            say("   the microphone did not hear it (match %.2f): no echo to speak of" % peak)
        else:
            say("   came back %.0f ms later, match %.2f (1.00 would be a perfect copy)" % (lag * 1000.0 / RATE, peak))
            say("   level in the microphone %.0f dB against what was played" % back)
            say("   a linear adaptive filter could remove about %.0f dB of it" % removable)
    heard = [l for l in files.get("events.txt", b"").decode(errors="replace").splitlines() if "heard, phrase finished" in l or "dropped as the app's own echo" in l or "sent to Hermes" in l]
    if heard and not quiet:
        say("\nwhat the app heard and sent:")
        for l in heard[:40]:
            clock, _, text = l.split(" ", 2)
            say("   " + clock + "  " + text[:110])
    if len(results) > 1 and not quiet:
        d = [r["delay"] for r in results if r["match"] >= 0.05]
        if d:
            say("\ndelay over the recording: %.0f to %.0f ms, middle %.0f ms" % (min(d), max(d), float(np.median(d))))
    return results


def selftest(folder):
    """Puts a known echo into the microphone of a real recording and checks that it is found."""
    files = load(folder)
    played = np.frombuffer(files["played.pcm"], dtype="<i2").astype(float)
    mic = np.zeros(len(files["mic.pcm"]) // 2)
    rows = [l.split() for l in files["mic.idx"].decode().splitlines() if l.strip()]
    b = np.array([int(r[0]) for r in rows]) / 2.0
    t = np.array([int(r[1]) for r in rows], dtype=float)
    slope, start = np.polyfit(b, t, 1)
    rng = np.random.default_rng(3)
    room = np.zeros(800)
    room[0], room[90], room[310], room[640] = 1.0, 0.5, -0.3, 0.15  # a direct path and three reflections
    delay_ms, gain = 230, 0.25
    for r in runs_of(files):
        piece = np.convolve(resample(played[r["off"] // 2:(r["off"] + r["n"]) // 2], r["rate"]), room)
        first = int((r["ns"] + delay_ms * 1e6 - start) / slope)
        piece = piece[:max(0, len(mic) - first)]
        if first >= 0:
            mic[first:first + len(piece)] += gain * piece
    mic += rng.normal(0, 20, len(mic))
    files["mic.pcm"] = np.clip(mic, -32768, 32767).astype("<i2").tobytes()
    res = [r for r in report(files, quiet=True) if r["match"] >= 0.05]
    ok = bool(res) and all(abs(r["delay"] - delay_ms) < 15 for r in res) and all(r["removable"] > 15 for r in res)
    print("artificial echo %d ms late: found at %s ms, removable %s dB -> %s" % (
        delay_ms, ", ".join("%.0f" % r["delay"] for r in res), ", ".join("%.0f" % r["removable"] for r in res), "OK" if ok else "WRONG"))
    return ok


if __name__ == "__main__":
    if len(sys.argv) == 3 and sys.argv[1] == "--selftest":
        sys.exit(0 if selftest(sys.argv[2]) else 1)
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    report(load(sys.argv[1]))
