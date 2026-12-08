package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/semantic"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// This opt-in contract joins the real local encoder, a dedicated pgvector
// database, native publication and the public HTTP reader. The small synthetic
// corpus checks integration and language coverage, not site relevance or tuning.
func TestLocalEmbeddingPublicSearch(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_LIVE_SEARCH") != "1" {
		t.Skip("requires an installed pinned local model and two disposable databases")
	}
	engine, dsn := ManagedTestDatabase(t)
	vectorDSN, vectorDatabase := os.Getenv("PRESSPROUT_TEST_SEMANTIC_DSN"), os.Getenv("PRESSPROUT_TEST_VECTOR_DATABASE")
	if !regexp.MustCompile(`^ps_[a-f0-9]{32}$`).MatchString(vectorDatabase) || vectorDatabase == os.Getenv("PRESSPROUT_TEST_DATABASE") {
		t.Fatal("expected a separate generated vector fixture database")
	}
	checkBackupTestDSN(t, storage.PostgreSQL, vectorDSN, vectorDatabase)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(storage.Migrate(ctx, engine, dsn))
	store, err := storage.Open(ctx, engine, dsn)
	must(err)
	defer store.Close()
	index, err := semantic.OpenIndex(vectorDSN)
	must(err)
	defer index.Close()
	must(index.Prepare(ctx))
	model, digest, origin := os.Getenv("PRESSPROUT_TEST_EMBEDDING_MODEL"), os.Getenv("PRESSPROUT_TEST_EMBEDDING_DIGEST"), os.Getenv("PRESSPROUT_TEST_EMBEDDING_ORIGIN")
	if origin == "" {
		origin = "http://127.0.0.1:11434"
	}
	encoder, err := semantic.NewEncoder(origin, model, digest, semantic.DefaultDimensions(model))
	must(err)
	epoch, err := store.RuntimeEpoch(ctx)
	must(err)
	search, err := semantic.NewSearch(store, index, encoder, epoch, 30*time.Second, 2)
	must(err)
	site, host, kind, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, storage.TypeDefinition{SiteID: site, TypeID: kind, Namespace: "search", Key: "article", Label: "Article"}))
	const crossLanguageQuery = "Відновлення статей з резервної копії бази даних"
	queries := []struct{ locale, text string }{
		{"ar", "استعادة المقالات من نسخة احتياطية لقاعدة البيانات"},
		{"bg", "Възстановяване на статии от архив на базата данни"},
		{"cs", "Obnovit články ze zálohy databáze"},
		{"da", "Gendan artikler fra en databasesikkerhedskopi"},
		{"de", "Artikel aus einer Datenbanksicherung wiederherstellen"},
		{"el", "Ανάκτηση άρθρων από αντίγραφο ασφαλείας βάσης δεδομένων"},
		{"en", "Recover articles from database backup"},
		{"es", "Recuperar artículos desde una copia de seguridad"},
		{"fa", "بازیابی مقاله‌ها از نسخه پشتیبان پایگاه داده"},
		{"fi", "Artikkelien palauttaminen tietokannan varmuuskopiosta"},
		{"fr", "Restaurer les articles depuis une sauvegarde"},
		{"he", "שחזור מאמרים מגיבוי מסד הנתונים"},
		{"hr", "Vratiti članke iz sigurnosne kopije baze podataka"},
		{"hu", "Cikkek visszaállítása adatbázis biztonsági mentéséből"},
		{"id", "Memulihkan artikel dari cadangan basis data"},
		{"it", "Ripristinare articoli da un backup del database"},
		{"ja", "データベースのバックアップから記事を復元"},
		{"ko", "데이터베이스 백업에서 게시글 복원"},
		{"nb", "Gjenopprett artikler fra en sikkerhetskopi av databasen"},
		{"nl", "Artikelen herstellen vanuit een databaseback-up"},
		{"pl", "Przywracanie artykułów z kopii zapasowej bazy danych"},
		{"pt", "Recuperar artigos de uma cópia de segurança"},
		{"ro", "Restaurarea articolelor din copia de siguranță"},
		{"sk", "Obnovenie článkov zo zálohy databázy"},
		{"sv", "Återställ artiklar från en säkerhetskopia av databasen"},
		{"th", "กู้คืนบทความจากข้อมูลสำรองฐานข้อมูล"},
		{"tr", "Veritabanı yedeğinden makaleleri geri yükleme"},
		{"uk", crossLanguageQuery},
		{"vi", "Khôi phục bài viết từ bản sao lưu"},
		{"zh", "从数据库备份中恢复文章"},
	}
	settings, err := store.ReadingSettings(ctx, site, host)
	must(err)
	settings.Locales = nil
	for _, query := range queries {
		must(storage.ValidateSearchQuery(query.text))
		settings.Locales = append(settings.Locales, storage.HomepageLocale{Locale: query.locale})
	}
	_, err = store.SetReadingSettings(ctx, site, host, 0, settings)
	must(err)
	create := func(title, text, path, visibility string) storage.Snapshot {
		t.Helper()
		body, err := json.Marshal([]map[string]string{{"type": "paragraph", "text": text}})
		must(err)
		draft, err := store.CreateDraft(ctx, storage.CreateDraftInput{SiteID: site, TypeID: kind, OwnerID: actor, EditorID: actor, Locale: "en", Title: title, Slug: uuid.NewString(), Body: body})
		must(err)
		if visibility != "draft" {
			_, err = store.Publish(ctx, storage.PublishInput{PublicationChange: storage.PublicationChange{SiteID: site, ContentID: draft.ContentID, ActorID: actor, ExpectedVersion: draft.Version}, HostID: host, Revision: draft.Revision, Path: path, Visibility: visibility})
			must(err)
		}
		return draft
	}
	const recoveryTitle = "Database recovery"
	const recoveryText = "Restore a saved database backup to recover lost articles. Keep database backups and media files together, and verify the restored site before reopening it."
	recovery := create(recoveryTitle, recoveryText, "/recovery", "public")
	create("Growing tomatoes", "Tomato plants need sunlight, water and fertile soil. Water the roots regularly and support tall stems with stakes.", "/tomatoes", "public")
	create("Bicycle maintenance", "Repair a flat bicycle tyre by removing the wheel, finding the puncture in the inner tube, and applying a patch or replacing the tube.", "/bicycle", "public")
	create("Hidden recovery canary", recoveryText, "/hidden-recovery", "private")
	create("Draft recovery canary", recoveryText, "/draft-recovery", "draft")
	saved, err := store.SaveSearchSettings(ctx, site, host, 0, storage.SearchSettings{Mode: "keyword"})
	must(err)
	receipt, err := search.Rebuild(ctx, site, host, "en")
	must(err)
	if receipt.EmbeddedArticles != 3 || receipt.EmbeddedPassages != 3 {
		t.Fatal("index included hidden articles or lost public passages")
	}
	q := storage.ArchiveQuery{SiteID: site, HostID: host, Locale: "uk", Limit: 1}
	_, used, _, err := search.SearchLanguages(ctx, q, crossLanguageQuery)
	must(err)
	if used {
		t.Fatal("saved keyword policy used vectors")
	}
	saved, err = store.SaveSearchSettings(ctx, site, host, saved.Version, storage.SearchSettings{Mode: "hybrid", ProfileID: encoder.Profile()})
	must(err)
	items, used, partial, err := search.SearchLanguages(ctx, q, crossLanguageQuery)
	must(err)
	if !used || !partial || len(items) != 1 || items[0].ContentID != recovery.ContentID {
		t.Fatal("partial vector coverage was hidden or failed cross-language retrieval")
	}
	for _, query := range queries {
		if query.locale == "en" {
			continue
		}
		receipt, err = search.Rebuild(ctx, site, host, query.locale)
		must(err)
		if receipt.EmbeddedArticles != 0 {
			t.Fatal("empty language copied another locale's content")
		}
	}
	theme, err := rendering.Load("")
	must(err)
	handler, err := httpserver.NewPublicWithThemes(site, host, "https://search.example", store, func(context.Context) (*rendering.Renderer, error) { return theme, nil }, httpserver.PublicPageOptions{HybridSearch: search})
	must(err)
	var judgments []semantic.SearchJudgment
	start := time.Now()
	for _, query := range queries {
		t.Run(query.locale, func(t *testing.T) {
			q.Locale = query.locale
			found, used, partial, err := search.SearchLanguages(ctx, q, query.text)
			if err != nil || !used || partial || len(found) != 1 || found[0].ContentID != recovery.ContentID || found[0].Locale != "en" {
				t.Fatalf("live language retrieval failed: model=%s locale=%s used=%v partial=%v error=%v", model, query.locale, used, partial, err)
			}
			if query.locale != "en" {
				local, used, err := search.SearchHybrid(ctx, q, query.text)
				if err != nil || !used || len(local) != 0 {
					t.Fatal("same-language mode widened its scope")
				}
			}
			values := url.Values{"q": {query.text}, "mode": {"hybrid"}, "scope": {"all"}, "limit": {"1"}}
			request := httptest.NewRequest(http.MethodGet, "https://search.example/_pressprout/"+query.locale+"/search?"+values.Encode(), nil).WithContext(ctx)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			body := response.Body.String()
			if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("Referrer-Policy") != "no-referrer" || !strings.Contains(body, recoveryTitle) || strings.Contains(body, "recovery canary") {
				t.Fatalf("native HTTP search failed: locale=%s status=%d", query.locale, response.Code)
			}
			if query.locale == "ar" && !strings.Contains(body, `dir="rtl"`) {
				t.Fatal("Arabic public search lost RTL")
			}
		})
		judgments = append(judgments, semantic.SearchJudgment{Locale: query.locale, Query: query.text, Scope: "all", RelevantPaths: []string{"/recovery"}})
	}
	t.Logf("model=%s digest=%s dimensions=%d profile=%s languages=%d native_http_ms=%d", model, digest, semantic.DefaultDimensions(model), encoder.Profile(), len(queries), time.Since(start).Milliseconds())
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		must(os.WriteFile(path, data, 0600))
		return path
	}
	raw, err := json.Marshal(map[string]any{"queries": judgments})
	must(err)
	var output bytes.Buffer
	args := []string{"pressprout", "--engine", string(engine), "--dsn-file", write("primary.dsn", []byte(dsn)), "search", "evaluate", "--site-id", site.String(), "--host-id", host.String(), "--judgments-file", write("judgments.json", raw), "--search-vector-dsn-file", write("vector.dsn", []byte(vectorDSN)), "--search-model", model, "--search-model-digest", digest, "--search-ollama-origin", origin, "--search-timeout", "30s", "--search-max-distance", "2", "--require-complete-vectors"}
	must(Run(ctx, args, &output))
	var report searchEvaluationReport
	must(json.Unmarshal(output.Bytes(), &report))
	if len(report.Cases) != 30 || report.Summary.CompleteHybrid.Queries != 30 || report.Summary.Fallbacks != 0 || report.ProfileID != encoder.Profile() {
		t.Fatal("CLI report lost complete live-vector coverage or profile provenance")
	}
	for _, row := range report.Cases {
		if row.Ranked == nil || row.Ranked.Score.FirstRelevantRank != 1 {
			t.Fatal("CLI top result disagreed with native public search")
		}
	}
	must(store.Unpublish(ctx, storage.PublicationChange{SiteID: site, ContentID: recovery.ContentID, ActorID: actor, ExpectedVersion: recovery.Version + 1}))
	q.Locale = "uk"
	items, used, partial, err = search.SearchLanguages(ctx, q, crossLanguageQuery)
	must(err)
	if !used || partial {
		t.Fatal("withdrawal check did not use the retained complete index")
	}
	for _, item := range items {
		if item.ContentID == recovery.ContentID {
			t.Fatal("withdrawn article survived stale vector hydration")
		}
	}
	_, err = store.SaveSearchSettings(ctx, site, host, saved.Version, storage.SearchSettings{Mode: "keyword"})
	must(err)
	_, used, _, err = search.SearchLanguages(ctx, q, crossLanguageQuery)
	must(err)
	if used {
		t.Fatal("saved disable did not stop live vector retrieval")
	}
}
