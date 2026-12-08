package semantic

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// The same corpus and queries exercise both drivers through the production
// interface. Index creation and inference are outside the reader measurement.
func BenchmarkVectorIndexNearest(b *testing.B) {
	const dimensions = 1024
	for _, engine := range []string{"pgvector", "mariadb"} {
		b.Run(engine, func(b *testing.B) {
			var index VectorIndex
			var err error
			env := "PRESSPROUT_TEST_SEMANTIC_DSN"
			if engine == "mariadb" {
				env = "PRESSPROUT_TEST_SEMANTIC_MARIADB_DSN"
			}
			dsn := os.Getenv(env)
			if dsn == "" {
				b.Skipf("set %s to a disposable vector database", env)
			}
			if os.Getenv("PRESSPROUT_TEST_SEMANTIC_DISPOSABLE") != "1" {
				b.Fatal("benchmark requires a disposable vector database")
			}
			if engine == "mariadb" {
				index, err = OpenMariaDBIndex(dsn, dimensions)
			} else {
				index, err = OpenIndex(dsn)
			}
			if err != nil {
				b.Fatal(err)
			}
			defer index.Close()
			if err := index.Prepare(b.Context()); err != nil {
				b.Fatal(err)
			}

			randomVector := func(random *rand.Rand) []float32 {
				vector := make([]float32, dimensions)
				for i := range vector {
					vector[i] = 2*random.Float32() - 1
				}
				return vector
			}
			var queries [4][]float32
			random := rand.New(rand.NewPCG(55, 23))
			for i := range queries {
				queries[i] = randomVector(random)
			}
			type score struct {
				id       uuid.UUID
				distance float64
			}
			var rankings [len(queries)][]score
			scope := Scope{SiteID: uuid.New(), HostID: uuid.New(), Profile: "nearest-1024"}
			for lang, locale := range []string{"en", "uk"} {
				scope.Locale = locale
				random := rand.New(rand.NewPCG(79, uint64(lang)))
				err := index.Rebuild(b.Context(), scope, func(_ func(storage.PublishedItem) (bool, error), put func(storage.PublishedItem, [][]float32) error) error {
					for n := 1; n <= 3000; n++ {
						id := uuid.UUID{6: 0x40, 8: 0x80}
						binary.BigEndian.PutUint32(id[12:], uint32(n))
						item := storage.PublishedItem{SiteID: scope.SiteID, HostID: scope.HostID, Locale: locale, ContentID: id, Revision: 1, Generation: 1}
						vectors := [][]float32{randomVector(random), randomVector(random), randomVector(random)}
						if err := put(item, vectors); err != nil {
							return err
						}
						// Rank the requested locale independently in double precision.
						if locale == "uk" {
							for q, query := range queries {
								best := 2.0
								for _, vector := range vectors {
									best = min(best, benchmarkCosineDistance(vector, query))
								}
								rankings[q] = append(rankings[q], score{id, best})
							}
						}
					}
					return nil
				})
				if err != nil {
					b.Fatal(err)
				}
			}

			const limit = 20
			for q, query := range queries {
				slices.SortFunc(rankings[q], func(a, c score) int {
					return cmp.Or(cmp.Compare(a.distance, c.distance), bytes.Compare(a.id[:], c.id[:]))
				})
				items, err := index.Nearest(b.Context(), scope, query, limit, 1.1)
				if err != nil || len(items) != limit {
					b.Fatalf("query %d returned %d articles: %v", q, len(items), err)
				}
				for rank, item := range items {
					if item.ContentID != rankings[q][rank].id {
						b.Fatalf("query %d at rank %d: got %s, want %s", q, rank+1, item.ContentID, rankings[q][rank].id)
					}
				}
			}

			var timings []time.Duration
			for b.Loop() {
				query := queries[len(timings)%len(queries)]
				started := time.Now()
				items, err := index.Nearest(b.Context(), scope, query, limit, 1.1)
				timings = append(timings, time.Since(started))
				if err != nil || len(items) != limit {
					b.Fatalf("reader returned %d articles: %v", len(items), err)
				}
			}
			slices.Sort(timings)
			for _, p := range []int{50, 95} {
				rank := (p*len(timings) + 99) / 100
				b.ReportMetric(float64(timings[rank-1])/float64(time.Millisecond), fmt.Sprintf("p%d-ms", p))
			}
		})
	}
}

func benchmarkCosineDistance(a, b []float32) float64 {
	var dot, aa, bb float64
	for i, v := range a {
		x, y := float64(v), float64(b[i])
		dot += x * y
		aa += x * x
		bb += y * y
	}
	return 1 - dot/math.Sqrt(aa*bb)
}
