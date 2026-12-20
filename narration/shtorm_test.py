import unittest

from shtorm import normalize, split_text


class ShtormTest(unittest.TestCase):
    def test_normalizes_lexical_accents_without_changing_manual_stress(self):
        accents = {"дождём": "дожд+ём", "фонарь": "фон+арь",
                   "замок": "з+амок", "звонок": "звон+ок"}
        text = "Звонок, дождем и замок. Ма́рина!"
        self.assertEqual(normalize(text, accents, {"дождем": "дождём"}, {"замок"}),
                         "Звоно́к, дождём и замок. Ма́рина!")

    def test_respects_contextual_yo_in_prepared_text(self):
        text = "Все готовы, всё готово. Всем спасибо, обо всём."
        yo = {"все": "всё", "всё": "все", "всем": "всём", "всём": "всем"}
        self.assertEqual(normalize(text, {}, yo, {}), text)

    def test_prefers_punctuation_and_preserves_text_between_segments(self):
        prefix = "Снова " * 20 + "раздался звонок."
        rest = "Потом " + "очень " * 20 + "тихо."
        expected = [prefix, rest]
        self.assertEqual(split_text(prefix + " " + rest), expected)


if __name__ == "__main__":
    unittest.main()
