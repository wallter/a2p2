package web

import (
	"os"
	"testing"

	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestMain(m *testing.M) { os.Exit(surfacetest.InOwnHome(m.Run)) }
