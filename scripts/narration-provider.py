#!/usr/bin/env python3
import contextlib
import importlib.util
import io
import json
import struct
import sys
import wave
from pathlib import Path

import numpy as np

adapter, root, mode = sys.argv[1:4]
protocol = sys.stdout.buffer
with contextlib.redirect_stdout(sys.stderr):
    spec = importlib.util.spec_from_file_location("narration_adapter", adapter)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
synthesize = None

for line in sys.stdin:
    payload = b""
    try:
        request = json.loads(line)
        provider, voice = request["voice"].split(":", 1)
        if provider != mode:
            raise ValueError("Неизвестный движок озвучивания")
        with contextlib.redirect_stdout(sys.stderr):
            if synthesize is None:
                synthesize = module.load(Path(root), mode)
            samples, sample_rate = synthesize(request["text"], voice, request["language"])
        samples = np.asarray(samples, dtype=np.float32).reshape(-1)
        if samples.size and np.isfinite(samples).all():
            output = io.BytesIO()
            with wave.open(output, "wb") as wav:
                wav.setparams((1, 2, int(sample_rate), 0, "NONE", "not compressed"))
                wav.writeframes(np.rint(np.clip(samples, -1, 1) * 32767).astype("<i2").tobytes())
            payload = output.getvalue()
    except Exception as error:
        # Текст книги не попадает в журнал при сбое модели.
        print(type(error).__name__, file=sys.stderr)
    protocol.write(struct.pack(">I", len(payload)))
    protocol.write(payload)
    protocol.flush()
