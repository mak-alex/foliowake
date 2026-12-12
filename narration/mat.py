import hashlib
import types


def load(root, mode):
    assets = root / mode
    source = assets / "inference_onnx.py"
    program = source.read_bytes()
    if hashlib.sha256(program).hexdigest() != "2a718a68bcf04feafcbb9737da714d065c9eeb29a7c71653ae749c259d4d0194":
        raise ValueError("Сценарий Mat-TTS не соответствует проверенной версии")
    module = types.ModuleType("mat_tts_v1")
    exec(compile(program, source, "exec"), module.__dict__)
    model = module.MatchaRuOnnxTTS(assets / "onnx", precision="int8", provider="cpu", threads=4)

    def synthesize(text, voice, language):
        speaker, _, style = voice.partition("-")
        return model.synthesize(text, speaker=speaker, style=style or "neutral"), model.sample_rate

    return synthesize
