package homedir

import (
	"fmt"
	"os"
	"path/filepath"
)

// CacheRoot is the machine's cache folder: JACKSTAY_CACHE (which must be absolute), else
// `<jackstay home>/cache`, so `~/.jackstay/cache` by default. It is not set in jackstay.json.
func CacheRoot() (string, error) {
	if chosen := os.Getenv("JACKSTAY_CACHE"); chosen != "" {
		if !filepath.IsAbs(chosen) {
			return "", fmt.Errorf("JACKSTAY_CACHE must be an absolute path, so every checkout names the same folder: %s", chosen)
		}
		return chosen, nil
	}
	home, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "cache"), nil
}
