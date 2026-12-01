package semantic

import (
	"context"
	"math"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"
)

// TestLocalEmbeddingProfile is deliberately opt-in. It exercises the actual
// production encoder against an already installed, explicitly pinned local
// model. Its tiny synthetic corpus is a compatibility smoke test, not a model
// benchmark, threshold calibration, or acceptance for any site's content.
func TestLocalEmbeddingProfile(t *testing.T) {
	if os.Getenv("PRESSPROUT_TEST_LIVE_EMBEDDINGS") != "1" {
		t.Skip("set PRESSPROUT_TEST_LIVE_EMBEDDINGS=1 with an installed model and digest")
	}
	model := os.Getenv("PRESSPROUT_TEST_EMBEDDING_MODEL")
	digest := os.Getenv("PRESSPROUT_TEST_EMBEDDING_DIGEST")
	origin := os.Getenv("PRESSPROUT_TEST_EMBEDDING_ORIGIN")
	if origin == "" {
		origin = "http://127.0.0.1:11434"
	}
	dimensions := []int{DefaultDimensions(model)}
	if model == "embeddinggemma:300m" {
		dimensions = []int{128, 256, 512, 768}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()
	passages := []string{
		"Database recovery\n\nRestore a saved database backup to recover lost articles. Keep database backups and media files together, and verify the restored site before reopening it.",
		"Growing tomatoes\n\nTomato plants need sunlight, water and fertile soil. Water the roots regularly and support tall stems with stakes.",
		"Bicycle maintenance\n\nRepair a flat bicycle tyre by removing the wheel, finding the puncture in the inner tube, and applying a patch or replacing the tube.",
	}
	queries := []struct{ locale, text string }{
		{"en", "How can I recover articles from a database backup?"},
		{"uk", "Як відновити статті з резервної копії бази даних?"},
		{"ar", "كيف أستعيد المقالات من نسخة احتياطية لقاعدة البيانات؟"},
		{"es", "¿Cómo recupero artículos desde una copia de seguridad de la base de datos?"},
		{"ja", "データベースのバックアップから記事を復元するにはどうすればよいですか？"},
		{"zh", "如何从数据库备份中恢复文章？"},
	}
	profiles := make(map[string]bool)
	for _, dimension := range dimensions {
		t.Run(strconv.Itoa(dimension), func(t *testing.T) {
			encoder, err := NewEncoder(origin, model, digest, dimension)
			if err != nil {
				t.Fatal(err)
			}
			if profiles[encoder.Profile()] {
				t.Fatal("different dimensions shared an index profile")
			}
			profiles[encoder.Profile()] = true
			start := time.Now()
			vectors, err := encoder.Passages(ctx, passages)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("model=%s dimensions=%d profile=%s passages=%d elapsed_ms=%d", model, dimension, encoder.Profile(), len(vectors), time.Since(start).Milliseconds())
			for _, query := range queries {
				start := time.Now()
				vector, err := encoder.Query(ctx, query.text)
				if err != nil {
					t.Fatal(err)
				}
				distances := make([]float64, len(vectors))
				for index, candidate := range vectors {
					distances[index] = embeddingDistance(vector, candidate)
				}
				best := slices.Min(distances)
				t.Logf("locale=%s expected_distance=%.6f closest_distance=%.6f elapsed_ms=%d", query.locale, distances[0], best, time.Since(start).Milliseconds())
				if math.IsNaN(best) || math.IsInf(best, 0) || distances[0] >= slices.Min(distances[1:]) {
					t.Fatalf("expected recovery passage was not closest for %s", query.locale)
				}
			}
		})
	}
}

func embeddingDistance(a, b []float32) float64 {
	var dot, aa, bb float64
	for index, value := range a {
		x, y := float64(value), float64(b[index])
		dot += x * y
		aa += x * x
		bb += y * y
	}
	return 1 - dot/math.Sqrt(aa*bb)
}
