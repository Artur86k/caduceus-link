"""Set up or verify local recognition in the existing OmniVoice environment."""
import argparse
import importlib
import importlib.util
import os
from pathlib import Path
import re
import subprocess
import sys

MODEL = "Systran/faster-whisper-base"
FILES = ("config.json", "model.bin", "tokenizer.json", "vocabulary.txt")
PROFILE = re.compile(r"(en_US|uk_UA|de_DE|fr_FR|es_ES|ru_RU|zh_CN)-[a-zA-Z0-9_]{1,32}-OmniVoice")


def ask(question):
    return input(question + " [y/N] ").strip().lower() in ("y", "yes")


def verify_runtime(root):
    if sys.prefix == sys.base_prefix or not Path(sys.prefix).samefile(root / ".venv-omni-gpu"):
        raise RuntimeError("Run Setup-Voice-Recognition.bat with the OmniVoice virtual environment.")
    for name in ("omni_cuda.py", "omni-model/config.json", "omni-model/model.safetensors"):
        if not (root / name).is_file():
            raise RuntimeError(f"Missing {root / name}. Complete OmniVoice setup first.")
    for module in ("omnivoice", "torch", "soundfile", "numpy", "huggingface_hub"):
        if importlib.util.find_spec(module) is None:
            raise RuntimeError(f"Missing {module}. Complete OmniVoice setup first.")
    for wav in (root / "omni-voices").glob("*.wav"):
        txt = wav.with_suffix(".txt")
        if (PROFILE.fullmatch(wav.stem) and wav.is_file() and wav.stat().st_size
                and txt.is_file() and txt.stat().st_size):
            return
    raise RuntimeError("Add a matching OmniVoice .wav and .txt profile in omni-voices first.")


def prepare(install):
    if importlib.util.find_spec("faster_whisper") is None:
        if not install or not ask("Install faster-whisper 1.2.1 and dependencies in this environment?"):
            raise RuntimeError("Missing faster-whisper. Run the batch file with --setup.")
        subprocess.run([sys.executable, "-I", "-m", "pip", "--require-virtualenv",
                        "install", "faster-whisper==1.2.1"], check=True)
        importlib.invalidate_caches()

    from huggingface_hub import hf_hub_download, try_to_load_from_cache
    if not all(isinstance(try_to_load_from_cache(MODEL, f), str) for f in FILES):
        if not install or not ask(f"Download multilingual {MODEL} from Hugging Face into your cache?"):
            raise RuntimeError("Whisper Base is missing or incomplete. Run with --setup to download it.")
        for name in FILES:
            hf_hub_download(MODEL, name)

    print("Testing Whisper Base locally with one second of generated silence...")
    import numpy as np
    from faster_whisper import WhisperModel
    model = WhisperModel("base", device="cpu", compute_type="int8", local_files_only=True)
    segments, _ = model.transcribe(np.zeros(16000, dtype=np.float32), language="en",
                                   beam_size=1, temperature=0, condition_on_previous_text=False)
    list(segments)
    print("Offline CPU recognition test passed. No microphone audio was collected.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_mutually_exclusive_group(required=True)
    modes.add_argument("--check", action="store_true", help="Verify without installing or starting Desktop")
    modes.add_argument("--setup", action="store_true", help="Offer to install missing recognition files")
    modes.add_argument("--start", action="store_true", help="Verify offline and launch Desktop")
    args = parser.parse_args()
    root = Path(os.environ["CADUCEUS_OMNIVOICE"]).resolve()
    print(f"OmniVoice folder: {root}")
    verify_runtime(root)
    desktop_env = dict(os.environ, CADUCEUS_OMNIVOICE=str(root))
    if not args.setup:
        os.environ["HF_HUB_OFFLINE"] = "1"
    prepare(args.setup)
    print("In Desktop, enable Make the voice on this PC. On Android, open Settings > Voice")
    print("and enable Fast local recognition or Real-time conversation.")
    if args.start or (args.setup and ask("Start Desktop with OmniVoice now? Quit any running copy first.")):
        exe = Path(__file__).resolve().with_name("caduceus-desktop.exe")
        if not exe.is_file():
            raise RuntimeError("Extract the entire Windows Desktop ZIP before launching.")
        subprocess.Popen([str(exe)], cwd=exe.parent, env=desktop_env)


if __name__ == "__main__":
    try:
        main()
    except (Exception, KeyboardInterrupt) as exc:
        print(f"Voice recognition setup stopped: {exc or 'cancelled'}", file=sys.stderr)
        sys.exit(1)
