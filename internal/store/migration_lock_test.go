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

	const wantBaseline = "f998435a6ac319721f21fc40418d719518bf5b819fe52378f6ca4f8981967660d5acb2b612abc38de591d383fecabb04"
	wantSteps := []struct {
		name   string
		digest string
	}{
		{"migrations[0] (24->25 dropDeadStep)", "8b0b0bd067a898f937cedda87ad1fd66d73c03a681f1ec17fa05c273e9a99b0616e501b855886f1c57a9a4e03dcaf701"},
		{"migrations[1] (25->26 headsStep)", "2f001c8fb6ef9bafec0188d64e4a4061135c1ae32771d0c2e31fdb8d6b16a7158a892f108a44f805286da34712977510"},
		{"migrations[2] (26->27 missingStep)", "65c80e4f21bc0aceea68e5e9560a834f95984896afa2ea765ec4c9888eb7f2f4d9fbe572c810aaa24c4964690cac10f7"},
		{"migrations[3] (27->28 sessionsStep)", "7a925a172dd0b39f629da4ff396237684a081fcdf66077461e023f60aade25c4c39d5860baa37f789df12764e7155eb6"},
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
