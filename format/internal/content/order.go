package content

import (
	"cmp"
	"strings"
)

// CompareNaturalNames сравнивает числовые части имён без ограничения длины.
func CompareNaturalNames(left, right string) int {
	for len(left) != 0 && len(right) != 0 {
		a, b := digitPrefix(left), digitPrefix(right)
		if a > 0 && b > 0 {
			numberA, numberB := strings.TrimLeft(left[:a], "0"), strings.TrimLeft(right[:b], "0")
			if diff := cmp.Compare(len(numberA), len(numberB)); diff != 0 {
				return diff
			}
			if diff := strings.Compare(numberA, numberB); diff != 0 {
				return diff
			}
			left, right = left[a:], right[b:]
			continue
		}
		if diff := cmp.Compare(left[0], right[0]); diff != 0 {
			return diff
		}
		left, right = left[1:], right[1:]
	}
	return cmp.Compare(len(left), len(right))
}

func digitPrefix(value string) int {
	n := 0
	for n < len(value) && value[n] >= '0' && value[n] <= '9' {
		n++
	}
	return n
}
