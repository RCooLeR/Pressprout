package storage

import "testing"

func TestPersonalKeyHistoryConstraintExpression(t *testing.T) {
	const expected = "operation_idin'article','save'"
	for _, clause := range []string{
		"(`operation_id` in ('article','save'))",
		"(\"operation_id\" IN (_binary'article', _binary'save'))",
		"(`operation_id` in (_utf8mb4\\'article\\',_utf8mb4\\'save\\'))",
		"(`operation_id` in (_utf8mb3\\'article\\',_utf8mb3\\'save\\'))",
	} {
		if got := personalKeyLegacyOperationExpression(clause); got != expected {
			t.Fatalf("owned expression was not recognized: %q", got)
		}
	}
	for _, clause := range []string{
		"operation_id IN ('ARTICLE','save')",
		"operation_id IN ('art icle','save')",
		"operation_id IN ('arti(cle','save')",
		"operation_id IN ('article_utf8mb4','save')",
		"operation_id IN ('article_binary','save')",
		"operation_id IN (_utf8mb4\\'article_utf8mb4\\',_utf8mb4\\'save\\')",
		"operation_id IN (_binary\\'article_binary\\',_binary\\'save\\')",
		"operation_id IN (_utf8mb4\\'article\\',_utf8mb4'save')",
		"operation_id IN (_utf8mb4\\'article',_utf8mb4\\'save\\')",
		"operation_id IN (_utf8mb4\\'art\\icle\\',_utf8mb4\\'save\\')",
		"operation_id IN (_latin1'article',_latin1'save')",
		"operation_id IN ('article','save') OR TRUE",
		"operation_id IN ('article','save','history')",
		"other_operation_id IN ('article','save')",
	} {
		if personalKeyLegacyOperationExpression(clause) == expected {
			t.Fatal("unowned expression was recognized")
		}
	}
	if personalKeyLegacyOperationExpression("operation_id IN (_utf8mb4\\'\\',_utf8mb4\\'article\\',_utf8mb4\\'save\\',_utf8mb4\\'unsupported\\')") != "operation_idin'','article','save','unsupported'" {
		t.Fatal("owned event expression was not recognized")
	}
}
