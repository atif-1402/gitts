package tui

import (
	"os"
	"testing"

	"github.com/atif-1402/gitts/internal/testutil"
)

func TestMain(m *testing.M) {
	testutil.IsolateProcess()
	os.Exit(m.Run())
}
