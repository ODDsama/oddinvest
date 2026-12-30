package domain

// Plural — форма слова при числі: 1 рух, 2 рухи, 5 рухів.
func Plural(n int, one, few, many string) string {
	d, h := n%10, n%100
	switch {
	case d == 1 && h != 11:
		return one
	case d >= 2 && d <= 4 && (h < 10 || h >= 20):
		return few
	default:
		return many
	}
}
