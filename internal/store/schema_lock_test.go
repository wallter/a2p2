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

	const wantBaseline = "ec56bca50fa2a9385a2ed4e39d87abe7d40411db377fd085b2f4f4bc6f87b8bba8d89b40637304c1197713ca4efd96ea"
	wantSteps := []struct {
		name   string
		digest string
	}{
		{"migrations[0] (27->28 levelsStep)", "d8a854507f6ef9e1bc1cdc22e59408e36492109b9d8e5950fa9e21a937405e25f4bac06da0809bff8ae5f3f82c320856"},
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
