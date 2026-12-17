package core

type VerifiedRecord struct{ r *Record }

func (r *Record) Verified(keys Keys) (*VerifiedRecord, error) {
	if err := r.VerifySignature(keys); err != nil {
		return nil, err
	}
	return &VerifiedRecord{r}, nil
}

func (v *VerifiedRecord) ok() bool { return v != nil && v.r != nil }

func (v *VerifiedRecord) Fields() RecordFields {
	if !v.ok() {
		return RecordFields{}
	}
	return v.r.Fields()
}

func (v *VerifiedRecord) ID() string {
	if !v.ok() {
		return ""
	}
	return v.r.ID()
}

func (v *VerifiedRecord) Author() string {
	if !v.ok() {
		return ""
	}
	return v.r.Author()
}

func (v *VerifiedRecord) BodyHash() string {
	if !v.ok() {
		return ""
	}
	return v.r.BodyHash()
}

func (v *VerifiedRecord) Size() int64 {
	if !v.ok() {
		return 0
	}
	return v.r.Size()
}

func (v *VerifiedRecord) Header() []byte {
	if !v.ok() {
		return nil
	}
	return v.r.Header()
}

func (v *VerifiedRecord) Sig() []byte {
	if !v.ok() {
		return nil
	}
	return v.r.Sig()
}

func (v *VerifiedRecord) Body() []byte {
	if !v.ok() {
		return nil
	}
	return v.r.Body()
}

func (v *VerifiedRecord) WithoutBody() *VerifiedRecord {
	if !v.ok() {
		return &VerifiedRecord{}
	}
	return &VerifiedRecord{v.r.WithoutBody()}
}

func (v *VerifiedRecord) Wire() []byte {
	if !v.ok() {
		return nil
	}
	return v.r.Wire()
}

type VerifiedEntry struct{ e *Entry }

func (e *Entry) Verified(keys Keys) (*VerifiedEntry, error) {
	if err := e.VerifySignature(keys); err != nil {
		return nil, err
	}
	return &VerifiedEntry{e}, nil
}

func (v *VerifiedEntry) ok() bool { return v != nil && v.e != nil }

func (v *VerifiedEntry) Fields() EntryFields {
	if !v.ok() {
		return EntryFields{}
	}
	return v.e.Fields()
}

func (v *VerifiedEntry) ID() string {
	if !v.ok() {
		return ""
	}
	return v.e.ID()
}

func (v *VerifiedEntry) Author() string {
	if !v.ok() {
		return ""
	}
	return v.e.Author()
}

func (v *VerifiedEntry) Key() *PublicKey {
	if !v.ok() {
		return nil
	}
	return v.e.Key()
}

func (v *VerifiedEntry) Header() []byte {
	if !v.ok() {
		return nil
	}
	return v.e.Header()
}

func (v *VerifiedEntry) Sig() []byte {
	if !v.ok() {
		return nil
	}
	return v.e.Sig()
}

func (v *VerifiedEntry) Wire() []byte {
	if !v.ok() {
		return nil
	}
	return v.e.Wire()
}
