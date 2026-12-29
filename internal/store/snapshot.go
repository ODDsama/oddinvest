// Добовий знімок і реєстр його колонок.
//
// Колонку доводилось вписувати у ВІСІМ місць, і десять із них ламались
// тихо. Найтихіше — перелік `ON CONFLICT DO UPDATE SET`: пропустиш там
// колонку, і вставка працює, а повторний запис того самого дня її не
// оновлює НІКОЛИ. Жодної помилки, жодного тесту; помітно стає на кривій
// за півроку. Далі за тихістю йдуть позиційні `Scan` і `VALUES(?,…)`, де
// сусідні int64 можна поміняти місцями без наслідків для компілятора.
//
// Тепер колонка описується один раз, а SQL і аргументи будуються з опису.

package store

import (
	"encoding/json"
	"strings"

	"github.com/ODDsama/oddinvest/internal/domain"
)

// UnmarshalJSON — рядок знімка з дампу. Колонки, у яких «тоді не
// рахували» — це −1 (eur_share_bp 0061, accrued_uah 0063, month_need_uah
// 0081), у дампі,
// старшому за них, відсутні й доти читались нулем, тобто ВИМІРЯНИМ нулем:
// дельти періоду порівнювали «з купоном» проти «без». Відсутнє поле тепер
// −1; явний нуль лишається нулем.
//
// account_uah і idle_uah зі старого дампу пропускаються: колонок немає з
// 0068 (рахунків застосунок не веде).
func (s *Snapshot) UnmarshalJSON(b []byte) error {
	type plain Snapshot
	// Прогноз дати мети (0075) — те саме, обгорткою noForecast.
	p := plain(noForecast(Snapshot{EURShareBP: -1, AccruedUAH: -1, MonthNeedUAH: -1}))
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*s = Snapshot(p)
	return nil
}

// Snapshot — рядок добового знімка для графіка «факт vs модель».
//
// Він же формат знімка в бекапі: json-теги тут саме для цього. Доти поруч
// жила окрема BackupSnapshot із тими самими полями й тими самими іменами —
// друга структура, яку треба було не забути оновити.
type Snapshot struct {
	Date         domain.Date `json:"date"`
	InvestedUAH  int64       `json:"invested_uah"`
	NominalUAHEq int64       `json:"nominal_uah_eq"`
	USDShareBP   int64       `json:"usd_share_bp"`
	// EURShareBP — частка EUR у капіталі того дня, базисні пункти (0061).
	// Пара до USDShareBP, але з ІНШИМ означенням «невідомо»: тут це −1, а
	// не 0, бо 0 % — законна частка («євро немає»), і зводити її з «тоді
	// не рахували» означало б намалювати рівну лінію нуля як вимір. Тому
	// й без omitempty: −1 мусить пережити бекап. Довід повністю — у шапці
	// міграції; тут він скорочений, щоб наступний не «полагодив» знак.
	EURShareBP int64 `json:"eur_share_bp"`
	// Поля нижче додавались пізніше за сам знімок, і всі вони
	// `omitempty`: бекап, зроблений до появи колонки, читається
	// по-старому — там, де поля немає, лишається нуль, тобто те саме
	// «тоді не рахували», що й у самій колонці. Виняток стоїть ВИЩЕ:
	// EURShareBP теж пізній, але тримається біля своєї пари, бо валютні
	// частки читають разом, — і саме тому має інше «невідомо».
	UninvestedUAH  int64 `json:"uninvested_uah"`
	MonthTargetUAH int64 `json:"month_target_uah,omitempty"`
	// MonthNeedUAH — «Треба»: скільки на місяць, щоб дійти до мети, з нуля
	// (0081; чим відрізняється від сусіда вище — у шапці міграції). −1 = «тоді
	// не рахували» або мети не було, нуль — вимір, тож без omitempty.
	MonthNeedUAH int64 `json:"month_need_uah"`
	// FundsUAH — сертифікати фондів у грн-екв. DepositsUAH — тіло
	// банківських вкладів. Нуль у старих рядках в обох означає «тоді не
	// рахували», а не «не було»: колонки з'явились пізніше за самі
	// інструменти (міграції 0012 і 0016).
	FundsUAH    int64 `json:"funds_uah,omitempty"`
	DepositsUAH int64 `json:"deposits_uah,omitempty"`
	// FundsCostUAH — за скільки ці сертифікати куплені (0018). Разом із
	// InvestedUAH і DepositsUAH дає повну собівартість портфеля, без якої
	// прибуток на кривій не намалюєш: InvestedUAH — це лише облігації.
	FundsCostUAH int64 `json:"funds_cost_uah,omitempty"`
	// ReserveUAH — резерв («матрац») у грн-екв. (0021).
	ReserveUAH int64 `json:"reserve_uah,omitempty"`
	// NPFUAH — пенсійні активи в грн-екв., NPFCostUAH — сума внесків
	// (0029). Пара, а не одне число, і друге не косметичне: прибуток на
	// кривій рахується як капітал мінус собівартість, тож без внесків у
	// собівартості він завищився б рівно на весь пенсійний баланс.
	NPFUAH     int64 `json:"npf_uah,omitempty"`
	NPFCostUAH int64 `json:"npf_cost_uah,omitempty"`
	// GoalsUAH — цілі накопичення в грн-екв. (0040). Окремо від
	// ReserveUAH, бо це різні гроші з різною долею: подушку тримають, щоб
	// не витратити, ціль — щоб витратити у названу дату. Злиті в одне
	// число, вони зробили б рядок «було → стало» непоясненним рівно в
	// місяць, коли людина закрила ціль і купила річ.
	GoalsUAH int64 `json:"goals_uah,omitempty"`
	// NetWorthUAH — чистий капітал: капітал МІНУС борги (0048). Окремою
	// колонкою, а не правкою capital_uah: на капіталі стоять частки,
	// драбина, ліміти й XIRR, і відʼємний доданок зламав би суму 100.
	//
	// Нуль у старих рядках означає «тоді не рахували», а не «боргів не
	// було»: лінія на кривій мусить обриватись там, де починаються нулі.
	NetWorthUAH int64 `json:"net_worth_uah,omitempty"`
	// AccruedUAH — накопичений купон паперів того дня, грн-екв. (0063).
	// Частина капіталу знімка: облігації в капіталі — «номінал +
	// накопичений купон». −1 = «тоді не рахували» (довід у міграції), тож
	// без omitempty — інакше −1 не пережив би бекапу.
	AccruedUAH int64 `json:"accrued_uah"`
	// FC* — прогнозна дата мети «за фактом» і входи, з яких її пораховано
	// (0075; словник і довід — у шапці міграції). −1 = «тоді не рахували»,
	// тож без omitempty, як і в сусіда вище.
	FCGoalYM      int64 `json:"fc_goal_ym"`
	FCGoalUAH     int64 `json:"fc_goal_uah"`
	FCPaceUAH     int64 `json:"fc_pace_uah"`
	FCDevalBP     int64 `json:"fc_deval_bp"`
	FCRateUAHBP   int64 `json:"fc_rate_uah_bp"`
	FCRateUSDBP   int64 `json:"fc_rate_usd_bp"`
	FCRateEURBP   int64 `json:"fc_rate_eur_bp"`
	FCTerminalBP  int64 `json:"fc_terminal_bp"`
	FCGlideMonths int64 `json:"fc_glide_months"`
}

// ForecastColPrefix — початок назв колонок прогнозу (0075). За ним їх
// відрізняють від грошей і часток портфеля ті, хто віддає знімок назовні.
const ForecastColPrefix = "fc_"

// Особливі значення FCGoalYM і milestone_etas.eta_ym поруч із РРРРММ.
const (
	GoalNotCounted = -1 // тоді не рахували
	GoalNever      = 0  // не досягається за горизонт моделі
	GoalReached    = 1  // вже досягнуто
)

// noForecast — знімок, у якому прогнозу не рахували: усі fc_ на −1.
func noForecast(sn Snapshot) Snapshot {
	for _, c := range snapshotCols {
		if strings.HasPrefix(c.Name, ForecastColPrefix) {
			*c.Ptr(&sn) = -1
		}
	}
	return sn
}

// snapshotCol — одна колонка знімка. Ptr дає доступ до поля структури,
// тож із одного опису будуються і аргументи запису, і цілі для Scan.
type snapshotCol struct {
	Name string
	Ptr  func(*Snapshot) *int64
}

// snapshotCols — УСІ числові колонки знімка, крім ключа `date`.
//
// Порядок тут довільний, але мусить бути сталий: із нього виводяться і
// SELECT, і Scan, тож він однаково діє на обидва боки й розійтись вони не
// можуть.
//
// Додаючи колонку: міграція, рядок сюди, і поле в структурі вище. Решта —
// SaveSnapshot, ListSnapshots, бекап і /api/snapshots — підхопить сама.
var snapshotCols = []snapshotCol{
	{"invested_uah", func(s *Snapshot) *int64 { return &s.InvestedUAH }},
	{"nominal_uah_eq", func(s *Snapshot) *int64 { return &s.NominalUAHEq }},
	{"usd_share_bp", func(s *Snapshot) *int64 { return &s.USDShareBP }},
	{"eur_share_bp", func(s *Snapshot) *int64 { return &s.EURShareBP }},
	{"uninvested_uah", func(s *Snapshot) *int64 { return &s.UninvestedUAH }},
	{"month_target_uah", func(s *Snapshot) *int64 { return &s.MonthTargetUAH }},
	{"month_need_uah", func(s *Snapshot) *int64 { return &s.MonthNeedUAH }},
	{"funds_uah", func(s *Snapshot) *int64 { return &s.FundsUAH }},
	{"deposits_uah", func(s *Snapshot) *int64 { return &s.DepositsUAH }},
	{"funds_cost_uah", func(s *Snapshot) *int64 { return &s.FundsCostUAH }},
	{"reserve_uah", func(s *Snapshot) *int64 { return &s.ReserveUAH }},
	{"npf_uah", func(s *Snapshot) *int64 { return &s.NPFUAH }},
	{"npf_cost_uah", func(s *Snapshot) *int64 { return &s.NPFCostUAH }},
	{"goals_uah", func(s *Snapshot) *int64 { return &s.GoalsUAH }},
	{"net_worth_uah", func(s *Snapshot) *int64 { return &s.NetWorthUAH }},
	{"accrued_uah", func(s *Snapshot) *int64 { return &s.AccruedUAH }},
	{"fc_goal_ym", func(s *Snapshot) *int64 { return &s.FCGoalYM }},
	{"fc_goal_uah", func(s *Snapshot) *int64 { return &s.FCGoalUAH }},
	{"fc_pace_uah", func(s *Snapshot) *int64 { return &s.FCPaceUAH }},
	{"fc_deval_bp", func(s *Snapshot) *int64 { return &s.FCDevalBP }},
	{"fc_rate_uah_bp", func(s *Snapshot) *int64 { return &s.FCRateUAHBP }},
	{"fc_rate_usd_bp", func(s *Snapshot) *int64 { return &s.FCRateUSDBP }},
	{"fc_rate_eur_bp", func(s *Snapshot) *int64 { return &s.FCRateEURBP }},
	{"fc_terminal_bp", func(s *Snapshot) *int64 { return &s.FCTerminalBP }},
	{"fc_glide_months", func(s *Snapshot) *int64 { return &s.FCGlideMonths }},
}

// SnapshotColumns — імена числових колонок знімка, для споживачів поза
// пакетом (наприклад, щоб віддати їх у JSON, не переписуючи список).
func SnapshotColumns() []string {
	out := make([]string, 0, len(snapshotCols))
	for _, c := range snapshotCols {
		out = append(out, c.Name)
	}
	return out
}

// SnapshotValue — значення колонки за іменем. Разом із SnapshotColumns
// дає повний обхід знімка без знання про його поля.
func SnapshotValue(sn *Snapshot, col string) int64 {
	for _, c := range snapshotCols {
		if c.Name == col {
			return *c.Ptr(sn)
		}
	}
	return 0
}

// snapshotColumnList — "date, invested_uah, …" для SELECT та INSERT.
func snapshotColumnList() string {
	return "date, " + strings.Join(SnapshotColumns(), ", ")
}

// snapshotPlaceholders — "?,?,…" рівно під snapshotColumnList.
func snapshotPlaceholders() string {
	return strings.TrimSuffix(strings.Repeat("?,", len(snapshotCols)+1), ",")
}

// snapshotUpsertSet — "col=excluded.col, …" для ON CONFLICT. Ключ `date`
// сюди не входить: він і є те, за чим конфлікт.
func snapshotUpsertSet() string {
	parts := make([]string, 0, len(snapshotCols))
	for _, c := range snapshotCols {
		parts = append(parts, c.Name+"=excluded."+c.Name)
	}
	return strings.Join(parts, ", ")
}

// snapshotArgs — значення в порядку snapshotColumnList.
func snapshotArgs(sn *Snapshot) []any {
	out := make([]any, 0, len(snapshotCols)+1)
	out = append(out, string(sn.Date))
	for _, c := range snapshotCols {
		out = append(out, *c.Ptr(sn))
	}
	return out
}

// snapshotScanTargets — куди читати, у тому самому порядку. date окремо:
// у БД це TEXT, а в структурі domain.Date.
func snapshotScanTargets(sn *Snapshot, date *string) []any {
	out := make([]any, 0, len(snapshotCols)+1)
	out = append(out, date)
	for _, c := range snapshotCols {
		out = append(out, c.Ptr(sn))
	}
	return out
}
