package browser

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// Find returns the path of a Chromium-based browser, or "".
func Find() string {
	switch runtime.GOOS {
	case "windows":
		for _, app := range []string{
			`Google\Chrome\Application\chrome.exe`, `Microsoft\Edge\Application\msedge.exe`,
			`BraveSoftware\Brave-Browser\Application\brave.exe`, `Chromium\Application\chrome.exe`,
		} {
			for _, root := range []string{"PROGRAMFILES", "PROGRAMFILES(X86)", "LOCALAPPDATA"} {
				if dir := os.Getenv(root); dir != "" && isFile(filepath.Join(dir, app)) {
					return filepath.Join(dir, app)
				}
			}
		}
	case "darwin":
		for _, app := range []string{"Google Chrome", "Microsoft Edge", "Brave Browser", "Chromium"} {
			if path := "/Applications/" + app + ".app/Contents/MacOS/" + app; isFile(path) {
				return path
			}
		}
	default:
		for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser",
			"microsoft-edge", "brave-browser"} {
			if path, err := exec.LookPath(name); err == nil {
				return path
			}
		}
	}
	return ""
}

func isFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}
