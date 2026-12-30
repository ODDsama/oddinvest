package domain

import "testing"

// Текст помилки розбору людина читає під формою, тож він каже, що зробити, а не
// чим зайнятий Go («parsing time "" as "2006-01-02"», «переповнення int64»).
func TestInputErrorsReadable(t *testing.T) {
	text := func(_ any, err error) string {
		if err == nil {
			return "без помилки"
		}
		return err.Error()
	}
	for _, c := range []struct{ name, got, want string }{
		{"порожня дата", text(ParseDate("")), "вкажи дату"},
		{"неіснуючий день", text(ParseDate("2026-02-30")), "не схоже на дату: «2026-02-30»"},
		{"порожнє число", text(ParseDecimalToMinor(" ", "UAH")), "впиши число"},
		{"літери", text(ParseDecimalToMinor("12 грн", "UAH")), "«12 грн» — не число"},
		{"завелике", text(ParseDecimalToMinor("99999999999999999999", "UAH")), "число завелике"},
	} {
		if c.got != c.want {
			t.Errorf("%s: %q, чекали %q", c.name, c.got, c.want)
		}
	}
}
