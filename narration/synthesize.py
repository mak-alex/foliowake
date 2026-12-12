import contextlib
import importlib.util
import io
import json
import struct
import sys
import wave
from pathlib import Path

from kittenml import KittenTTS2Tiny

root = Path(sys.argv[1]).resolve()
models = {}
english_ready = False
protocol = sys.stdout.buffer

for line in sys.stdin:
    try:
        request = json.loads(line)
        mode, voice = request["voice"].split(":", 1)
        language = request["language"]
        with contextlib.redirect_stdout(sys.stderr):
            if language == "en" and not english_ready:
                if importlib.util.find_spec("en_core_web_sm") is None:
                    raise RuntimeError("Английская языковая модель не установлена")
                import torch
                torch.set_num_threads(2)
                torch.set_num_interop_threads(1)
                english_ready = True
            if mode not in models:
                models[mode] = KittenTTS2Tiny(
                    str(root / mode), weights={"mini": "int8", "nano": "int4"}[mode], threads=2
                )
            model = models[mode]
            audio = model.generate(request["text"], voice=voice, language=language)
        out = io.BytesIO()
        if audio.size:
            with wave.open(out, "wb") as wav:
                wav.setparams((1, 2, model.sample_rate, 0, "NONE", "not compressed"))
                wav.writeframes((audio * 32767).astype("<i2").tobytes())
        payload = out.getvalue()
    except Exception:
        payload = b""
    protocol.write(struct.pack(">I", len(payload)))
    protocol.write(payload)
    protocol.flush()
