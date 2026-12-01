"""Runs an adaptive echo canceller over a diagnostic recording of the Caduceus Link app, to see how
much of the app's own voice such a filter really removes in that place.

usage: echo_sim.py RECORDING [BULK_DELAY_MS [TAIL_MS]]

The filter is a partitioned frequency-domain adaptive filter, the same kind as the Speex canceller
built into the app. The played sound is first moved later by BULK_DELAY_MS (found with
echo_report.py, a little less than the smallest delay seen); the filter then covers TAIL_MS after that.
It has no protection against the user talking at the same time, so the numbers are a little
pessimistic where somebody speaks over the answer.
"""
import os
import sys

import numpy as np

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from echo_report import RATE, load, resample, runs_of

F = 256  # samples in one block: 16 ms


def simulate(mic, ref, tail_ms, mu=0.4):
    M = max(1, int(tail_ms * RATE / 1000) // F)
    n = min(len(mic), len(ref)) // F
    W = np.zeros((M, F + 1), dtype=complex)
    X = np.zeros((M, F + 1), dtype=complex)
    P = np.ones(F + 1) * 1e3
    out = np.zeros(n * F)
    prev = np.zeros(F)
    for k in range(n):
        x = ref[k * F:(k + 1) * F]
        d = mic[k * F:(k + 1) * F]
        X = np.roll(X, 1, axis=0)
        X[0] = np.fft.rfft(np.concatenate([prev, x]))
        prev = x
        y = np.fft.irfft((W * X).sum(axis=0))[F:]
        e = d - y
        out[k * F:(k + 1) * F] = e
        S = (np.abs(X) ** 2).sum(axis=0)
        if (x * x).mean() > 100:  # adapt only while something is being played
            P = 0.9 * P + 0.1 * S
            E = np.fft.rfft(np.concatenate([np.zeros(F), e]))
            # the step is measured against the louder of the usual and the present level, so a
            # sentence that starts after a silence cannot throw the filter off
            W += mu * np.conj(X) * E / (np.maximum(P, S) + 1e-6)
            w = np.fft.irfft(W, axis=1)
            w[:, F:] = 0  # the constraint that keeps each partition one block long
            W = np.fft.rfft(w, axis=1)
    return out


def main():
    files = load(sys.argv[1])
    bulk = int(sys.argv[2]) if len(sys.argv) > 2 else 430
    tail = int(sys.argv[3]) if len(sys.argv) > 3 else 256
    mic = np.frombuffer(files["mic.pcm"], dtype="<i2").astype(float)
    played = np.frombuffer(files["played.pcm"], dtype="<i2").astype(float)
    rows = [l.split() for l in files["mic.idx"].decode().splitlines() if l.strip()]
    b = np.array([int(r[0]) for r in rows]) / 2.0
    t = np.array([int(r[1]) for r in rows], dtype=float)
    slope, start = np.polyfit(b, t, 1)
    ref = np.zeros(len(mic))
    spans = []
    for r in runs_of(files):
        piece = resample(played[r["off"] // 2:(r["off"] + r["n"]) // 2], r["rate"])
        first = int((r["ns"] + bulk * 1e6 - start) / slope)
        piece = piece[:max(0, len(ref) - first)]
        if first >= 0 and len(piece):
            ref[first:first + len(piece)] += piece
            if np.sqrt((piece ** 2).mean()) > 30:
                spans.append((first, first + len(piece)))
    out = simulate(mic, ref, tail)
    print("played sound moved later by %d ms, filter covers %d ms after that" % (bulk, tail))
    print("%8s %8s %10s %10s %9s" % ("from s", "length s", "mic level", "left over", "removed"))
    tb = ta = 0.0
    for a, z in spans:
        z = min(z, len(out))
        if z - a < RATE:
            continue
        # in pieces of five seconds, so that learning and drifting show
        for s in range(a, z, 5 * RATE):
            e = min(s + 5 * RATE, z)
            if e - s < RATE // 2:
                continue
            act = np.abs(ref[s:e]) > 0  # only where the reference is not the silence between sentences
            before, after = (mic[s:e] ** 2).mean(), (out[s:e] ** 2).mean()
            print("%8.1f %8.1f %10.0f %10.0f %8.1f dB" % (s / RATE, (e - s) / RATE, np.sqrt(before), np.sqrt(after), 10 * np.log10(before / max(after, 1e-9))))
            if s > a:  # the first piece of each run is the filter still learning
                tb, ta = tb + before * (e - s), ta + after * (e - s)
    if ta:
        print("after the first five seconds of each run: %.1f dB removed on average" % (10 * np.log10(tb / ta)))
    quiet = np.ones(len(out), dtype=bool)
    for a, z in spans:
        quiet[max(0, a - RATE):z + RATE] = False
    if quiet.any():
        print("room without any speech from the app: level %.0f" % np.sqrt((mic[:len(out)][quiet] ** 2).mean()))


if __name__ == "__main__":
    main()
