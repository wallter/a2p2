package store

import (
	"crypto/sha512"
	"encoding/hex"
	"testing"
)

func schemaDigest(sql string) string {
	sum := sha512.Sum384([]byte(sql))
	return hex.EncodeToString(sum[:])
}

func TestShippedSchemaBaselineAndMigrationsAreImmutable(t *testing.T) {
	t.Parallel()

	const wantBaseline = "ea4783f8500ab7e570f7c82e0ebea492225af5a4e974f7a816d4e494f103b91d83fd8c441431a3effc5fdccf11cf62b5"
	wantSteps := []struct {
		name   string
		digest string
	}{
		{"migrations[0] (27->28 levelsStep)", "ea30e94114e5d5ad26b45b1a62a5286b84ab9dbc6ca04e4028f4108ce6e1e0dc62aa5fbe2e6359b2d502925b4ed00c44"},
	}

	if got := schemaDigest(baseline); got != wantBaseline {
		t.Errorf("[ARCH: immutable-schema] baseline SQL digest changed: got %s, want %s. Why: shipped baseline (v%d) must never be edited because existing homes only execute migrations above user_version (AGENTS.md). Fix: revert the edit to baseline and append a new step to store.migrations.",
			got, wantBaseline, baselineVersion)
	}
	if len(migrations) < len(wantSteps) {
		t.Fatalf("[ARCH: immutable-schema] len(migrations) = %d, fewer than shipped %d steps. Why: shipped migrations cannot be removed while older homes are supported. Fix: restore shipped migrations and append new steps.",
			len(migrations), len(wantSteps))
	}
	for i, w := range wantSteps {
		if got := schemaDigest(migrations[i]); got != w.digest {
			t.Errorf("[ARCH: immutable-schema] %s digest changed: got %s, want %s. Why: shipped schema migrations must never be mutated (AGENTS.md). Fix: revert the edit to %s and append a new migration step at the end of store.migrations.",
				w.name, got, w.digest, w.name)
		}
	}

	if schemaDigest(baseline+" ") == schemaDigest(baseline) {
		t.Fatal("schemaDigest failed to distinguish mutated SQL")
	}
}
