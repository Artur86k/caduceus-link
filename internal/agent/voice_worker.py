# The voice of Caduceus Link on the PC: text in, sound out, made here with Piper.
#
# The agent starts this once and keeps it running, so a voice is read from disk a single time.
# It speaks over its standard input and output:
#
#   in   one line of JSON: {"id": 7, "voice": "ru_RU-irina-medium", "text": "..."}
#        or, for text that several voices read in turn, one after another:
#        {"id": 7, "parts": [{"voice": "ru_RU-irina-medium", "text": "..."}, {"voice": "en_US-...", "text": "..."}]}
#        or, to read voices from disk ahead of time: {"id": 8, "load": ["...", "..."]}
#   out  one line of JSON: {"id": 7, "ok": true, "rate": 22050, "bytes": 123456}
#        followed by that many bytes of sound: 16-bit samples, one channel
#        or {"id": 7, "ok": false, "error": "..."} and no sound
#
# Nothing else is ever written to the standard output.
import json
import os
import re
import sys
import unicodedata

import numpy

out = sys.stdout.buffer
sys.stdout = sys.stderr  # whatever a library prints must not land between the sounds

from piper import PiperVoice  # noqa: E402

folder = sys.argv[1]
voices = {}


def voice(name):
    if name not in voices:
        if not re.fullmatch(r"[A-Za-z0-9_.\-]+", name):
            raise ValueError("no such voice")
        voices[name] = PiperVoice.load(os.path.join(folder, name + ".onnx"))
    return voices[name]


LINK = re.compile(r"\[([^\]]*)\]\([^)]*\)")
ADDRESS = re.compile(r"https?://\S+")
FENCE = re.compile(r"```.*?```", re.S)
MARKS = re.compile(r"[*_`#~|<>\\]+")
SPACES = re.compile(r"\s+")


def sayable(text):
    """Leaves out what is written for the eye: marks of formatting, addresses, little pictures."""
    text = FENCE.sub(" ", text)
    text = LINK.sub(r"\1", text)
    text = ADDRESS.sub(" ", text)
    text = MARKS.sub(" ", text)
    kept = []
    for ch in text:
        kind = unicodedata.category(ch)
        if kind in ("So", "Sk", "Cs", "Co", "Cn", "Cf") or 0xFE00 <= ord(ch) <= 0xFE0F:
            kept.append(" ")
        else:
            kept.append(ch)
    return SPACES.sub(" ", "".join(kept)).strip()


def speak(name, text):
    """The sound of one voice saying the text, and how many samples a second it has."""
    sound, rate = [], 0
    text = sayable(text)
    if text:
        for piece in voice(name).synthesize(text):
            sound.append(piece.audio_int16_bytes)
            rate = piece.sample_rate
    return b"".join(sound), rate


def fitted(sound, rate, want):
    """The same sound at another number of samples a second."""
    if rate == want or not sound:
        return sound
    a = numpy.frombuffer(sound, dtype=numpy.int16).astype(numpy.float32)
    at = numpy.linspace(0, len(a) - 1, int(len(a) * want / rate))
    return numpy.interp(at, numpy.arange(len(a)), a).astype(numpy.int16).tobytes()


def trimmed(sound, rate, before, after):
    """Cuts the silence a voice puts around what it says down to so many seconds on each side.

    Where one voice hands over to another in the middle of a sentence, the silence of both would
    add up to a pause that does not belong there."""
    a = numpy.frombuffer(sound, dtype=numpy.int16)
    loud = numpy.nonzero(numpy.abs(a.astype(numpy.int32)) > 250)[0]
    if len(loud) == 0:
        return sound
    first = max(0, int(loud[0]) - int(before * rate)) if before is not None else 0
    last = min(len(a), int(loud[-1]) + int(after * rate)) if after is not None else len(a)
    return a[first:last].tobytes()


def speak_parts(parts):
    made = []
    for p in parts:
        sound, rate = speak(p["voice"], p.get("text", ""))
        if sound:
            made.append((sound, rate))
    if not made:
        return b"", 0
    rate = made[0][1]
    out = []
    for i, (sound, r) in enumerate(made):
        sound = fitted(sound, r, rate)
        if len(made) > 1:
            sound = trimmed(sound, rate, 0.04 if i > 0 else None, 0.07 if i < len(made) - 1 else None)
        out.append(sound)
    return b"".join(out), rate


def answer(head, sound=b""):
    out.write(json.dumps(head).encode() + b"\n")
    if sound:
        out.write(sound)
    out.flush()


answer({"type": "hello"})
for line in sys.stdin.buffer:
    try:
        ask = json.loads(line.decode("utf-8"))
    except Exception:
        continue
    try:
        if "load" in ask:
            for name in ask["load"]:
                voice(name)
            answer({"id": ask.get("id"), "ok": True, "rate": 0, "bytes": 0})
            continue
        if "parts" in ask:
            sound, rate = speak_parts(ask["parts"])
        else:
            sound, rate = speak(ask["voice"], ask.get("text", ""))
        if not sound:
            answer({"id": ask.get("id"), "ok": False, "error": "nothing to say"})
            continue
        answer({"id": ask.get("id"), "ok": True, "rate": rate, "bytes": len(sound)}, sound)
    except Exception as e:  # one bad request must not end the voice
        answer({"id": ask.get("id"), "ok": False, "error": str(e)[:200]})
