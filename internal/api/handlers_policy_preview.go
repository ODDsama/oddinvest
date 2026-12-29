// Превʼю політики: що названі цілі означають для портфеля, який уже є.
//
// Питання приходить із «Політики»: набір налаштувань ставить пʼятнадцять
// чисел одним натиском, і доти єдине, що можна було побачити до запису, —
// різницю в САМИХ НАЛАШТУВАННЯХ. Скільки це гривень, чи вписується в ціль
// найдешевший папір, що станеться з видом, у якому вже лежать гроші, —
// з'ясовувалось лише після застосування.
//
// Власної арифметики тут немає жодної, і це головне в цьому файлі. Цілі в
// гривнях, дефіцит, здійсненність, транзит і щільність рахує buildRebalance
// (engine/state_rebalance.go) — та сама функція, що малює «Ризик» і живить
// помічника реінвесту. Превʼю лише підмінює налаштування й переказує її
// відповідь.
//
// Єдиний виняток — підсумок (policyPreviewSummary): суми тих самих рядків.
// Він тут, а не в браузері, саме через це правило: таблиця порівняння
// наборів мусить показувати числа, пораховані сервером.
//
// Кошика POST /api/whatif, з яким це превʼю колись стояло поруч, більше
// немає (ревізія 2026-10-03): питання тут про портфель, який є СЬОГОДНІ,
// під політикою, якої ще немає.
package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/settings"
	"github.com/ODDsama/oddinvest/internal/state"
	money "github.com/Rhymond/go-money"
)

// policyPreviewReq — та сама мапа ключ→значення, що йде в PUT /api/settings.
//
// Саме мапа, а не структура з пʼятнадцятьма полями: набір пише рівно ті
// ключі, які пише форма «Політики», і перелік у них один. Структура тут
// стала б п'ятнадцятим місцем, де ключ треба не забути.
type policyPreviewReq struct {
	Settings map[string]string `json:"settings"`
}

// policyPreviewResp — два розділи гіпотетичного стану, і обидва потрібні.
//
// Rebalance відповідає на «чого бракує до цілі» — у гривнях, з дефіцитом і
// здійсненністю. Concentration — на «де зібрано надто щільно» вже за НОВИМИ
// лімітами: набір, який ставить стелю на один папір нижче, ніж папір уже
// займає, кричатиме з першої секунди, і побачити це до запису дешевше.
//
// Решти документа тут немає навмисно. Превʼю відповідає на питання
// «що ці цілі означають», а не «а покажіть-но весь стан»: віддати доку
// цілком означало б, що наступний споживач почне читати з нього дюрацію,
// і маршрут тихо стане другим /api/summary — тільки з вигаданою політикою.
type policyPreviewResp struct {
	Rebalance     []state.RebalanceRow     `json:"rebalance"`
	Concentration []state.ConcentrationRow `json:"concentration"`
	Summary       policyPreviewSummary     `json:"summary"`
}

// policyPreviewSummary — ті самі два розділи одним рядком: щоб вісім
// наборів можна було покласти в одну таблицю й порівняти.
//
// ЛИШЕ ФАКТИ ПРО СЬОГОДНІШНІЙ ПОРТФЕЛЬ під цією політикою. Очікуваної
// дохідності набору тут немає й не буде: набір задає частки за видом і за
// валютою окремо, виміряної дохідності на клітинку «вид × валюта» в
// застосунку не існує (у фонду це обіцянка, у вкладу — набрана ставка), і
// добуток таких чисел виглядав би виміром, а був би порадою.
//
// Два дефіцити НЕ СКЛАДАЮТЬСЯ: це два виміри одних і тих самих грошей
// (гривня, якої бракує ОВДП, може бути тією самою, якої бракує долару), і
// сума подвоїла б її.
type policyPreviewSummary struct {
	// KindDeficitUAH / CurrencyDeficitUAH — скільки бракує до цілей за
	// видом і за валютою: сума додатних дефіцитів рядків із ціллю.
	KindDeficitUAH     state.Money `json:"kind_deficit_uah"`
	CurrencyDeficitUAH state.Money `json:"currency_deficit_uah"`
	// OutsideUAH — скільки вже лежить у видах, яким ця політика цілі не
	// дає (довідкові рядки buildRebalance).
	OutsideUAH state.Money `json:"outside_uah"`
	// Infeasible — скільки цілей менші за найдешевшу одиницю входу.
	Infeasible int `json:"infeasible"`
	// OverLimitCount — скільки рядків концентрації вже над лімітом цієї
	// політики. Суми перевищень тут немає навмисно: виміри (папір,
	// установа, рік) міряють ті самі гроші, і сума через них подвоїла б їх.
	OverLimitCount int `json:"over_limit_count"`
	// ReserveTargetUAH / ReserveGapUAH — ціль резерву й розрив до неї.
	// Порожні, коли місячних витрат не названо: рахувати ціль нема з чого.
	ReserveTargetUAH state.Money `json:"reserve_target_uah,omitzero"`
	ReserveGapUAH    state.Money `json:"reserve_gap_uah,omitzero"`
	// FirstPick — що «Що купити» показало б ПЕРШИМ під цією політикою: один
	// рядок порад і його реальна дохідність. Це єдине число тут, схоже на
	// дохідність, і воно НЕ дохідність набору: це відповідь на «з чого
	// почнеться перший день», яку дають порядок порад і цілі набору разом.
	// Порожньо, коли купити нема чого.
	FirstPick *engine.FirstPick `json:"first_pick,omitempty"`
}

func summarizePolicy(doc *state.Doc) policyPreviewSummary {
	zero := state.Major(0, money.UAH)
	out := policyPreviewSummary{KindDeficitUAH: zero, CurrencyDeficitUAH: zero, OutsideUAH: zero}
	for _, r := range doc.Rebalance {
		kind := r.Dimension == "kind"
		if r.TargetPct <= 0 {
			if kind {
				out.OutsideUAH = out.OutsideUAH.Add(r.CurrentUAH)
			}
			continue
		}
		if !r.Feasible {
			out.Infeasible++
		}
		if r.DeficitUAH.Major() <= 0 {
			continue
		}
		if kind {
			out.KindDeficitUAH = out.KindDeficitUAH.Add(r.DeficitUAH)
		} else {
			out.CurrencyDeficitUAH = out.CurrencyDeficitUAH.Add(r.DeficitUAH)
		}
	}
	for _, c := range doc.Concentration {
		if c.OverUAH.Major() > 0 {
			out.OverLimitCount++
		}
	}
	if doc.Reserve != nil {
		out.ReserveTargetUAH, out.ReserveGapUAH = doc.Reserve.TargetUAH, doc.Reserve.GapUAH
	}
	return out
}

// handlePolicyPreview — POST /api/policy/preview.
func (s *Server) handlePolicyPreview(w http.ResponseWriter, r *http.Request) {
	var req policyPreviewReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// Те саме зведення й та сама перевірка, що й у запису. Превʼю, яке
	// приймає не те, що PUT, показувало б числа, яких не буде.
	req.Settings = settings.Canonical(req.Settings)
	if err := settings.Validate(req.Settings); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	cur, err := s.st.AllSettings(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := settings.ValidateCombined(cur, req.Settings); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// Порожнє тіло — законний запит, і відповідь на нього чесна: це стан за
	// ЧИННОЇ політики. Окремої гілки він не потребує, бо порожня накладка
	// нічого не підміняє (Hypothetical.empty).
	now := time.Now()
	doc, err := s.BuildStateWith(r.Context(), now, engine.HypoSettings(req.Settings))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// Поради — за тим самим гіпотетичним документом: порядок і дефіцити в
	// них беруться з його налаштувань, тож перший рядок — саме той, який
	// стояв би першим після запису.
	sug, err := s.ReinvestSuggestions(r.Context(), now, doc)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out := policyPreviewResp{
		Rebalance:     doc.Rebalance,
		Concentration: doc.Concentration,
		Summary:       summarizePolicy(doc),
	}
	out.Summary.FirstPick = engine.FirstPickOf(sug)
	if err := s.Present(r.Context(), &out); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
