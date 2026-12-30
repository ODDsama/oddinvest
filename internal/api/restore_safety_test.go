package api

import (
	"encoding/json"
	"mime"
	"net/http"
	"os"
	"strings"
	"testing"
)

// Відновлення з бекапу лишає страхувальну копію бази — і каже, де вона.
func TestRestoreLeavesSafetyCopy(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	resp, dump := do(t, "GET", srv.URL+"/api/backup", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("бекап: %d", resp.StatusCode)
	}
	resp, body := do(t, "POST", srv.URL+"/api/restore", dump)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("відновлення: %d %s", resp.StatusCode, body)
	}
	var out struct {
		SafetyCopy string `json:"safety_copy"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.SafetyCopy, ".restore-") {
		t.Fatalf("страхувальної копії не названо: %s", body)
	}
	if _, err := os.Stat(out.SafetyCopy); err != nil {
		t.Errorf("копії %s немає на диску: %v", out.SafetyCopy, err)
	}
}

// Копії двох портфелів одного дня лягають поруч у теку завантажень: за назвою
// мусить бути видно, чия котра. Назва кирилицею, тож заголовок кодує її сам.
func TestBackupFileNamesThePortfolio(t *testing.T) {
	srv, _ := testHub(t)
	if resp, body := doP(t, "POST", srv.URL+"/api/portfolios", `{"slug":"peer","name":"Колега"}`, nil); resp.StatusCode != http.StatusCreated {
		t.Fatalf("створення: %d %s", resp.StatusCode, body)
	}
	name := func(slug string) string {
		t.Helper()
		resp, _ := doP(t, "GET", srv.URL+"/api/backup", "", inPortfolio(slug))
		_, p, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition"))
		if err != nil {
			t.Fatalf("%s: %v (%q)", slug, err, resp.Header.Get("Content-Disposition"))
		}
		return p["filename"]
	}
	if n := name("peer"); !strings.HasPrefix(n, "oddinvest-backup-Колега-") || !strings.HasSuffix(n, ".json") {
		t.Errorf("копія «Колеги» зветься %q", n)
	}
	if name("main") == name("peer") {
		t.Errorf("копії двох портфелів звуться однаково: %q", name("main"))
	}
}
