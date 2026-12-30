package api

import (
	"net/http"
	"strings"
	"testing"
)

// Видалене вдруге (з іншої вкладки) — 404 зі словом, що це було, а не тихе 204;
// валюта без курсу — помилка запиту, а не «зламався сервер».
func TestUnknownTargetsAreNamed(t *testing.T) {
	srv, _ := testServer(t)
	for _, c := range []struct {
		method, path string
		code         int
		text         string
	}{
		{"GET", "balancer?amount=100&currency=GBP", http.StatusBadRequest, "сума: немає курсу для GBP"},
		{"DELETE", "lots/999", http.StatusNotFound, "лот: не знайдено"},
		{"DELETE", "goal-ops/999", http.StatusNotFound, "рух цілі: не знайдено"},
	} {
		resp, b := do(t, c.method, srv.URL+"/api/"+c.path, "")
		if resp.StatusCode != c.code || !strings.Contains(b, c.text) {
			t.Errorf("%s %s: %d %s", c.method, c.path, resp.StatusCode, b)
		}
	}
}
