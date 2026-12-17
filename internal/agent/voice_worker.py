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
import base64
import io
import json
import os
import re
import sys
import unicodedata

import numpy

out = sys.stdout.buffer
sys.stdout = sys.stderr  # whatever a library prints must not land between the sounds

omni = None
if os.path.basename(__file__) == "worker-omni.py":
    import importlib.util
    import soundfile
    from pathlib import Path
    import torch
    profiles = Path(os.environ["CADUCEUS_OMNIVOICE"]) / "omni-voices"
    spec = importlib.util.spec_from_file_location("omni_cuda", os.path.join(os.environ["CADUCEUS_OMNIVOICE"], "omni_cuda.py"))
    backend = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(backend)
    omni = backend.load()
else:
    from piper import PiperVoice

folder = sys.argv[1]
voices = {}

def speaker(name):
    if not re.fullmatch(r"[a-z]{2}_[A-Z]{2}-[A-Za-z0-9_]{1,32}-OmniVoice", name):
        raise ValueError("invalid speaker name")
    wav, txt = profiles / (name + ".wav"), profiles / (name + ".txt")
    stamp = (wav.stat().st_mtime_ns, txt.stat().st_mtime_ns)
    if name not in voices or voices[name][0] != stamp:
        words = txt.read_text(encoding="utf-8-sig").strip()
        info = soundfile.info(wav)
        if not words or len(words)>500 or not 2 <= info.duration <= 15 or info.channels != 1 or info.samplerate != omni.sampling_rate:
            raise ValueError("Use a 2–15 second mono 24 kHz WAV with a matching transcript")
        samples, rate = soundfile.read(wav, dtype="float32")
        if not numpy.isfinite(samples).all() or numpy.max(numpy.abs(samples)) < .001:
            raise ValueError("empty speaker recording")
        prompt = omni.create_voice_clone_prompt(ref_audio=(samples, rate), ref_text=words, preprocess_prompt=False)
        voices[name] = (stamp, prompt)
    return voices[name][1]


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


def speak(name, text, steps=16):
    """The sound of one voice saying the text, and how many samples a second it has."""
    sound, rate = [], 0
    text = sayable(text)
    if text and omni is not None:
        lang = name.split("_")[0]
        prompt = speaker(name)
        with torch.inference_mode():
            # A short phrase can decode to silence. Keep the exact same
            # reference and try the full model before reporting a failure.
            for attempt, count in enumerate((steps, 16)):
                torch.manual_seed(43 if attempt and steps == 16 else 42)
                try:
                    samples = omni.generate(text=text, language=lang, voice_clone_prompt=prompt, num_step=count)[0]
                except ValueError as exc:
                    if attempt or "zero-size array" not in str(exc):
                        raise
                    continue
                if samples.size and numpy.isfinite(samples).all() and numpy.max(numpy.abs(samples)) >= .001:
                    break
            else:
                raise ValueError("empty or invalid speech")
        return (numpy.clip(samples, -1, 1)*32767).astype("<i2").tobytes(), omni.sampling_rate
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


def speak_parts(parts, steps=16):
    made = []
    for p in parts:
        sound, rate = speak(p["voice"], p.get("text", ""), steps)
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


def pack_speech(raw, rate):
    """Keep the encoder in the warm process when libsndfile supports MP3."""
    if rate != 24000:
        return raw, "pcm"
    try:
        packed = io.BytesIO()
        soundfile.write(packed, numpy.frombuffer(raw, dtype="<i2"), rate,
                        format="MP3", subtype="MPEG_LAYER_III",
                        bitrate_mode="CONSTANT", compression_level=0.73)
        data = packed.getvalue()
        # 48 kbps, MPEG-2 layer III, 24 kHz. Older libsndfile may ignore CBR.
        if len(data) >= 200 and data[:3] == b"\xff\xf3\x64":
            return data, "mp3"
    except (RuntimeError, ValueError, TypeError, OSError):
        pass
    return raw, "pcm"


def cached_recognizer():
    if omni is None:
        return False
    try:
        import importlib.util
        from huggingface_hub import try_to_load_from_cache
        return importlib.util.find_spec("faster_whisper") is not None and all(
            isinstance(try_to_load_from_cache("Systran/faster-whisper-base", filename), str)
            for filename in ("model.bin", "config.json", "tokenizer.json", "vocabulary.txt"))
    except Exception:
        return False


recognizer = None
recognizer_device = ""
fast_stt = cached_recognizer()


def free_vram():
    # Under Windows WDDM the CUDA allocator can report shared RAM as available.
    # Check physical memory on the device used by CTranslate2 instead.
    try:
        if os.name != "nt":
            return torch.cuda.mem_get_info(0)[0] // (1024 * 1024)
        import ctypes
        nvml = ctypes.WinDLL(str(Path(os.environ["SystemRoot"]) / "System32" / "nvml.dll"))
        if nvml.nvmlInit_v2():
            return 0
        try:
            handle = ctypes.c_void_p()
            memory = (ctypes.c_ulonglong * 3)()
            if not nvml.nvmlDeviceGetHandleByIndex_v2(0, ctypes.byref(handle)):
                if not nvml.nvmlDeviceGetMemoryInfo(handle, ctypes.byref(memory)):
                    return memory[1] // (1024 * 1024)
        finally:
            nvml.nvmlShutdown()
    except Exception:
        pass
    return 0


def load_recognizer(device):
    global recognizer, recognizer_device
    from faster_whisper import WhisperModel
    recognizer, recognizer_device = None, ""
    if device == "cuda" and os.name == "nt":
        # PyTorch may provide CUDA 13 while CTranslate2 still needs cuBLAS 12.
        import ctypes
        import importlib.util
        try:
            spec = importlib.util.find_spec("nvidia.cublas")
        except ModuleNotFoundError:
            spec = None
        for root in (spec.submodule_search_locations or []) if spec else []:
            for name in ("cublasLt64_12.dll", "cublas64_12.dll"):
                lib = Path(root) / "bin" / name
                if lib.is_file():
                    ctypes.WinDLL(str(lib))
    compute = "int8_float16" if device == "cuda" else "int8"
    recognizer = WhisperModel("base", device=device, compute_type=compute,
                              cpu_threads=5, local_files_only=True)
    recognizer_device = device
    if device == "cuda":
        # Resolve runtime libraries and run the first encoder pass before speech arrives.
        segments, _ = recognizer.transcribe(numpy.zeros(16000, dtype=numpy.float32), beam_size=1,
                                            temperature=0, condition_on_previous_text=False)
        list(segments)


def recognize(ask):
    if not fast_stt:
        raise ValueError("Offline recognition is unavailable")
    device = "cpu"
    if ask.get("realtime") and (recognizer_device == "cuda" or not ask["pcm"]):
        # Hysteresis leaves room for synthesis and avoids repeatedly retrying a failed GPU.
        if free_vram() >= (750 if recognizer_device == "cuda" else 1250):
            device = "cuda"
    try:
        if device != recognizer_device:
            load_recognizer(device)
        return decode(ask)
    except (RuntimeError, ValueError, OSError):
        if device != "cuda":
            raise
    load_recognizer("cpu")
    return decode(ask)


def decode(ask):
    if not ask["pcm"]:
        return ""  # pre-load only
    raw = base64.b64decode(ask["pcm"], validate=True)
    samples = numpy.frombuffer(raw, dtype="<i2").astype(numpy.float32) / 32768
    segments, _ = recognizer.transcribe(samples, language=ask.get("language") or None,
                                       beam_size=1, temperature=0, condition_on_previous_text=False)
    return "".join(s.text for s in segments if s.no_speech_prob < 0.6 or s.avg_logprob > -1).strip()


answer({"type": "hello", "fast_stt": fast_stt})
for line in sys.stdin.buffer:
    try:
        ask = json.loads(line.decode("utf-8"))
    except Exception:
        continue
    try:
        if "pcm" in ask:
            answer({"id": ask.get("id"), "ok": True, "transcript": recognize(ask),
                    "device": recognizer_device})
            continue
        if "load" in ask:
            if omni is None:
                for name in ask["load"]:
                    voice(name)
            else:
                with torch.inference_mode():
                    for name in ask["load"]:
                        speaker(name)
            answer({"id": ask.get("id"), "ok": True, "rate": 0, "bytes": 0})
            continue
        steps = {"realtime": 8, "fast": 8, "balanced": 12}.get(ask.get("mode"), 16)
        if "parts" in ask:
            sound, rate = speak_parts(ask["parts"], steps)
        else:
            sound, rate = speak(ask["voice"], ask.get("text", ""), steps)
        if not sound:
            answer({"id": ask.get("id"), "ok": False, "error": "nothing to say"})
            continue
        encoding = "pcm"
        if omni is not None:
            # Keep the attack of soft consonants. Leave the end of sentences intact.
            sound = trimmed(sound, rate, 0.075, None)
            if ask.get("pack"):
                sound, encoding = pack_speech(sound, rate)
        answer({"id": ask.get("id"), "ok": True, "rate": rate, "bytes": len(sound),
                "encoding": encoding}, sound)
    except Exception as e:  # one bad request must not end the voice
        answer({"id": ask.get("id"), "ok": False, "error": str(e)[:200]})
