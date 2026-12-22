package branch

import (
	"os"
	"testing"

	"github.com/zima-oss/jackstay/internal/testrepo"
)

func TestMain(m *testing.M) {
	testrepo.UseGitItself()
	os.Exit(m.Run())
}
