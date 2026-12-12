import hashlib


def load(root, mode):
    import torch

    package = root / mode / "v5_6_ru.pt"
    with package.open("rb") as source:
        if hashlib.file_digest(source, "sha256").hexdigest() != "04cc9b1d08ce38bcaa9d02c488d80d3e6806d17f7eaa7c95982f36a3cbf50b2e":
            raise ValueError("Пакет Silero не соответствует проверенной версии")
        source.seek(0)
        torch.set_num_threads(4)
        model = torch.package.PackageImporter(source).load_pickle("tts_models", "model")
    model.to(torch.device("cpu"))
    rate = 24000

    def synthesize(text, voice, language):
        with torch.inference_mode():
            audio = model.apply_tts(text=text, speaker=voice, sample_rate=rate)
        return audio.detach().numpy(), rate

    return synthesize
