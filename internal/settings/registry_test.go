package settings

import (
	"reflect"
	"strings"
	"testing"

	"github.com/ODDsama/oddinvest/internal/state"
)

// Реєстр налаштувань і SettingsDoc мусять описувати те саме.
//
// Саме цей зв'язок і був порваний: `monthly_target_uah` лишився полем
// документа й сутністю в Home Assistant після того, як бекенд прибрав
// ключ, тож кожен рух слайдера давав 400 — і жодна перевірка про це не
// знала. Тепер ключ описується в одному місці, а цей тест не дає
// реєстру й документу розійтись у будь-який бік.
func TestSettingsRegistryMatchesDoc(t *testing.T) {
	// Поля SettingsDoc, які НЕ походять від ключа: їх виводить сам
	// будівник. Кожне тут — із поясненням, інакше список стане смітником.
	derived := map[string]string{
		"monthly_target_uah":   "виводиться з цілі й дедлайну, а не задається",
		"monthly_expenses_uah": "переклад monthly_expenses у гривні (ResolveUAH)",
		"goal_amount_uah":      "переклад goal_amount у гривні (ResolveUAH)",
	}

	docFields := map[string]bool{}
	st := reflect.TypeOf(state.SettingsDoc{})
	for i := 0; i < st.NumField(); i++ {
		tag := st.Field(i).Tag.Get("json")
		name := strings.Split(tag, ",")[0]
		if name == "" || name == "-" {
			continue
		}
		docFields[name] = true
	}

	// Реєстр → документ.
	for _, d := range Registry {
		if d.Num == nil && d.Str == nil {
			continue // ключ навмисно не публікується (import_since)
		}
		if !docFields[d.Key] {
			t.Errorf("реєстр знає ключ %q, а в SettingsDoc такого поля немає", d.Key)
		}
	}
	// Документ → реєстр.
	inRegistry := map[string]bool{}
	for _, d := range Registry {
		if d.Num != nil || d.Str != nil {
			inRegistry[d.Key] = true
		}
	}
	for f := range docFields {
		if inRegistry[f] {
			continue
		}
		if _, ok := derived[f]; ok {
			continue
		}
		t.Errorf("SettingsDoc віддає %q, якого немає в реєстрі — задати його буде нічим, "+
			"а PUT відповість 400", f)
	}

	// Кожне числове налаштування мусить писати в *float64, і навпаки:
	// доти список numericSettings був окремим, тож «додав ключ, забув про
	// валідацію» ніде не спливало.
	for _, d := range Registry {
		if d.Num != nil && d.Str != nil {
			t.Errorf("ключ %q описаний і як число, і як рядок", d.Key)
		}
	}
}

// Сума часток перевіряється над злиттям чинного з накладкою: форма валют
// не несе видових часток, і навпаки.
func TestValidateCombinedShares(t *testing.T) {
	cur := map[string]string{"usd_target_share_pct": "60", "target_bonds_pct": "70"}
	cases := []struct {
		name  string
		patch map[string]string
		ok    bool
	}{
		{"валюта в межах", map[string]string{"eur_target_share_pct": "40"}, true},
		{"валюта понад сотню з чинним", map[string]string{"eur_target_share_pct": "41"}, false},
		{"заміна чинного знімає перевищення", map[string]string{"usd_target_share_pct": "10", "eur_target_share_pct": "90"}, true},
		{"види понад сотню", map[string]string{"target_funds_pct": "20", "target_npf_pct": "11"}, false},
		{"порожнє прибирає", map[string]string{"target_bonds_pct": "", "target_funds_pct": "100"}, true},
		{"округлення трьох третин", map[string]string{"target_bonds_pct": "33.34", "target_funds_pct": "33.33", "target_deposits_pct": "33.33"}, true},
		{"валюта й вид не складаються", map[string]string{"eur_target_share_pct": "40", "target_funds_pct": "30"}, true},
	}
	for _, c := range cases {
		err := ValidateCombined(cur, c.patch)
		if (err == nil) != c.ok {
			t.Errorf("%s: err=%v, чекали ok=%v", c.name, err, c.ok)
		}
	}
}
