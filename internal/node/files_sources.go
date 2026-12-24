package node

import (
	"path/filepath"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/store"
)

// The files a send gives, opened and checked before any byte is copied.

// sendSources are the opened files of one send, by their place in it.
type sendSources struct {
	src     map[int]*store.Source
	size    map[int]int64
	total   int64
	refusal error // the first file that cannot be attached
}

func (o *sendSources) close() {
	for _, src := range o.src {
		src.Close()
	}
}

func (o *sendSources) refuse(err error) {
	if o.refusal == nil {
		o.refusal = err
	}
}

func (f *Files) openSources(files []string) *sendSources {
	o := &sendSources{src: map[int]*store.Source{}, size: map[int]int64{}}
	for i, p := range files {
		if strings.HasPrefix(p, KeptPrefix) {
			continue
		}
		_ = f.m.hookAt("files:open")
		src, err := f.m.st.OpenSource(p)
		if err != nil {
			fe := store.FileErrorOf("open", err)
			o.refuse(badFileFrom(attachWords(p, fe), fe))
			continue
		}
		o.src[i] = src
		if src.Size > core.MaxFileSize {
			o.refuse(&UserError{Code: ErrorInvalid,
				Msg: errorf("cannot attach %s: it is larger than the limit of %s", display.EscapeDisplay(p), sizeWords(core.MaxFileSize))})
			continue
		}
		if src.Size == 0 {
			o.refuse(&UserError{Code: ErrorInvalid, Msg: errorf("cannot attach %s: it is empty", display.EscapeDisplay(p))})
		}
		o.size[i] = src.Size
		o.total += src.Size
	}
	return o
}

func attachedName(path string) string {
	name := filepath.Base(path)
	if !core.ValidFileName(name) {
		name = store.SafeName(name)
	}
	return name
}

// checkManifest refuses a list of files that no manifest can hold, before
// anything is copied. The hashes are not known yet.
func (o *sendSources) checkManifest(files []string, prior *store.MessageFiles) {
	pre := store.SendDraft{}
	for i, p := range files {
		x := store.DraftFile{StagedFile: store.StagedFile{N: i, SHA384: placeholderSHA(i + 1), Size: o.size[i]}}
		if strings.HasPrefix(p, KeptPrefix) {
			ref, err := keptFile(prior, p)
			if err != nil {
				continue
			}
			x.Name, x.Size, x.Type = ref.Name, ref.Size, ref.Type
		} else if src := o.src[i]; src != nil {
			x.Name = attachedName(src.Path)
		} else {
			x.Name = attachedName(p)
		}
		pre.Files = append(pre.Files, x)
	}
	if _, err := core.EncodeManifest(draftManifest(pre, strings.Repeat("00", 16))); err != nil {
		o.refuse(badFile("the files break a manifest rule: " + err.Error()))
	}
}
