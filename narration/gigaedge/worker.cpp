#include "giga_edge/lib/data_reader/helpers.h"
#include "giga_edge/modules/tts/interpreter/backends/vits/interpreter.h"

#include <json/json.h>
#include <yaml-cpp/yaml.h>

#include <algorithm>
#include <cmath>
#include <cstdint>
#include <filesystem>
#include <iostream>
#include <sstream>
#include <stdexcept>
#include <string>
#include <vector>

namespace {

constexpr size_t max_audio_samples = 1'500'000;

void append_little(std::string& data, uint32_t number, int bytes) {
  for (int i = 0; i < bytes; ++i) {
    data.push_back(static_cast<char>(number >> (8 * i)));
  }
}

std::string wav(giga_edge::VitsTtsInterpreter& engine, uint32_t sample_rate, const Json::Value& request) {
  const auto voice = request["voice"].asString();
  const auto text = request["text"].asString();
  if ((voice != "gigaedge:voice_1" && voice != "gigaedge:voice_2") || request["language"].asString() != "ru" ||
      text.empty() || text.size() > 1920 || !engine.SetVoice(voice.substr(9)) || !engine.StartSynthesis(text)) {
    return {};
  }
  std::vector<float> samples;
  while (!engine.IsFinished()) {
    auto part = engine.GetAudioChunk();
    if (part.size() > max_audio_samples - samples.size()) {
      engine.StopSynthesis();
      return {};
    }
    samples.insert(samples.end(), part.begin(), part.end());
  }
  engine.StopSynthesis();
  if (samples.empty()) {
    return {};
  }

  const auto pcm_size = static_cast<uint32_t>(samples.size() * 2);
  std::string data = "RIFF";
  data.reserve(pcm_size + 44);
  append_little(data, pcm_size + 36, 4);
  data += "WAVEfmt ";
  append_little(data, 16, 4);
  append_little(data, 1, 2);
  append_little(data, 1, 2);
  append_little(data, sample_rate, 4);
  append_little(data, 2 * sample_rate, 4);
  append_little(data, 2, 2);
  append_little(data, 16, 2);
  data += "data";
  append_little(data, pcm_size, 4);
  for (auto sample : samples) {
    auto value = std::isfinite(sample) ? std::clamp(sample, -1.0F, 1.0F) : 0.0F;
    append_little(data, static_cast<uint16_t>(static_cast<int16_t>(std::lround(32767.0F * value))), 2);
  }
  return data;
}

void respond(const std::string& data) {
  const auto size = static_cast<uint32_t>(data.size());
  const char header[] = {static_cast<char>(size >> 24), static_cast<char>(size >> 16),
                         static_cast<char>(size >> 8), static_cast<char>(size)};
  std::cout.write(header, 4).write(data.data(), data.size()).flush();
}

}  // пространство имён

int main(int argc, char* argv[]) {
  if (argc != 2) {
    std::cerr << "Укажите путь к модели GigaEdge TTS\n";
    return 1;
  }
  try {
    const auto root = std::filesystem::absolute(argv[1]);
    const auto config = YAML::LoadFile((root / "config.yaml").string());
    const auto params = giga_edge::ParseConfig<giga_edge::VitsTtsInterpreterParams>(
        config["nodes"][0]["params"]["tts_interpreter_params"]);
    const auto rate = config["nodes"][1]["params"]["sample_rate"].as<uint32_t>();
    const auto reader = giga_edge::CreateDataReader(root.string());
    giga_edge::VitsTtsInterpreter engine;
    if (rate == 0 || rate > 96000 || !engine.Initialize(params, reader, nullptr)) {
      throw std::runtime_error("Не удалось открыть акустическую модель");
    }

    Json::CharReaderBuilder json;
    for (std::string line; std::getline(std::cin, line);) {
      try {
        Json::Value request;
        std::istringstream input(line);
        if (!Json::parseFromStream(json, input, &request, nullptr)) {
          respond({});
          continue;
        }
        respond(wav(engine, rate, request));
      } catch (const std::exception&) {
        engine.StopSynthesis();
        respond({});
      }
    }
  } catch (const std::exception& error) {
    std::cerr << "GigaEdge TTS: " << error.what() << '\n';
    return 1;
  }
}
