package cli

import (
	"fmt"
	"io"

	"github.com/HinaChono/GitOL/internal/version"
)

func runVersionCmd(stdout io.Writer) int {
	fmt.Fprintf(stdout, "gitol %s (commit %s, built %s)\n", version.Version, version.Commit, version.Date)
	return 0
}
