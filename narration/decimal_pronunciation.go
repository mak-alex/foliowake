package narration

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var commaDecimal = regexp.MustCompile(`[-+−]?[0-9]+,[0-9]+`)
var groupedDecimalTail = regexp.MustCompile(`^[0-9]{3}(?:[^0-9]|$)`)

// Russian decimal fractions use feminine cardinals for their whole and fractional parts.
func decimalCardinal(number int) string {
	text := shtormNumber(number)
	if prefix, ok := strings.CutSuffix(text, "один"); ok {
		return prefix + "одна"
	}
	if prefix, ok := strings.CutSuffix(text, "два"); ok {
		return prefix + "две"
	}
	return text
}

func russianCommaDecimals(text, before, after string) string {
	return rewriteSpeech(text, commaDecimal, func(prefix, token string) string {
		left, right := before+prefix, text[len(prefix)+len(token):]+after
		previous, _ := utf8.DecodeLastRuneInString(left)
		next, _ := utf8.DecodeRuneInString(right)
		if left != "" && !unicode.IsSpace(previous) && !strings.ContainsRune("([{«„“\"", previous) {
			return token
		}
		if right != "" && !unicode.IsSpace(next) {
			if !strings.ContainsRune(".,!?…;:)]}»”\"", next) {
				return token
			}
			if (next == '.' || next == ',') && len(right) > 1 {
				following, _ := utf8.DecodeRuneInString(right[1:])
				if !unicode.IsSpace(following) && !strings.ContainsRune(")]}»”\"", following) {
					return token
				}
			}
		}
		horizontal := func(r rune) bool { return unicode.IsSpace(r) && r != '\n' && r != '\r' }
		left = strings.TrimRightFunc(left, horizontal)
		right = strings.TrimLeftFunc(right, horizontal)
		previous, _ = utf8.DecodeLastRuneInString(left)
		if previous == '№' || strings.HasPrefix(right, "%") || strings.HasPrefix(right, "‰") {
			return token
		}
		value, sign := token, ""
		first, _ := utf8.DecodeRuneInString(value)
		switch first {
		case '+':
			sign, value = "плюс ", value[1:]
		case '-', '−':
			sign, value = "минус ", value[utf8.RuneLen(first):]
		}
		whole, fraction, _ := strings.Cut(value, ",")
		// shortcut: decimals through millionths, expand to longer scales if needed.
		if len(whole) > 6 || len(fraction) > 6 || len(whole) > 1 && whole[0] == '0' ||
			len(whole) == 3 && sign == "" && unicode.IsDigit(previous) ||
			len(fraction)%3 == 0 && horizontal(next) && groupedDecimalTail.MatchString(right) {
			return token
		}
		integer, _ := strconv.Atoi(whole)
		numerator, _ := strconv.Atoi(fraction)
		integerWords, fractionWords := decimalCardinal(integer), decimalCardinal(numerator)
		integerForm := "целых"
		if strings.HasSuffix(integerWords, "одна") {
			integerForm = "целая"
		}
		denominators := [...]string{"", "десятых", "сотых", "тысячных", "десятитысячных", "стотысячных", "миллионных"}
		denominator := denominators[len(fraction)]
		if strings.HasSuffix(fractionWords, "одна") {
			denominator = strings.TrimSuffix(denominator, "ых") + "ая"
		}
		return sign + integerWords + " " + integerForm + " " + fractionWords + " " + denominator
	})
}
