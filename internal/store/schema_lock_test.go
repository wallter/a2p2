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

	const wantBaseline = "ccce5b6b75934400d2e2cfed5c6270661cd5e33966d11c64da54a39a5d2d8d1efdf10615c7204caef1fb4b3b6b5153f3"
	wantSteps := []struct {
		name   string
		digest string
	}{
		{"migrations[0] (27->28 levelsStep)", "3d3522340cb74a3478dabb20bbe7f105e62fb3c12e2368cdb11eb92c40b873a40ec6807add3bf7c456209a0d79de29b3"},
		{"migrations[1] (28->29 positionsStep)", "f1021199d06676e7709f056295fd2b883b591c4bad263697d06dd5070cfb9eaf6734afaad7acacb19271eb97d6268990"},
		{"migrations[2] (29->30 grantsStep)", "4183b724ca42cdcba57b170c8b5e3b0ce9e9eed4a322874e043639d7eee1ca63b0eecfc24db0041545a7939f4a2c4d0c"},
		{"migrations[3] (30->31 clockStep)", "2ced86e5702313bced277b952c0a97fbacbe01f4011cfd80f31d6069a1e1b10385098f1873ea44e65d0482c113380599"},
	}

	if got := schemaDigest(baseline); got != wantBaseline {
		t.Errorf("[ARCH: immutable-schema] baseline SQL digest changed: got %s, want %s. Why: shipped baseline (v%d) must never be edited because existing homes only execute migrations above user_version (AGENTS.md). Fix: revert the edit to baseline and append a new step to store.migrations.",
			got, wantBaseline, baselineVersion)
	}
	if len(migrations) < len(wantSteps) {
		t.Fatalf("[ARCH: immutable-schema] len(migrations) = %d, fewer than shipped %d steps. Why: shipped migrations cannot be removed while older homes are supported. Fix: restore shipped migrations and append new steps.",
			len(migrations), len(wantSteps))
	}
	for i := len(wantSteps); i < len(migrations); i++ {
		t.Errorf("[ARCH: immutable-schema] migrations[%d] (%d->%d) has no digest here. Why: without one a later edit of the step passes unseen. Fix: add it with the step, and correct it only while no release has the step. It is now %s",
			i, oldestVersion+i, oldestVersion+i+1, schemaDigest(migrations[i]))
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
