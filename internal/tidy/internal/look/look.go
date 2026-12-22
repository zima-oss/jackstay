// Package look is the process view `jst tidy` judges a worktree by. It is a package of its own, internal
// to tidy, so that only tidy's own test helper (internal/tidy/tidytest) can put another in its place.
package look

import "github.com/zima-oss/jackstay/internal/proctree"

// Folders are the processes working in a folder, and whether every process of the account was seen.
var Folders = proctree.FoldersInside
