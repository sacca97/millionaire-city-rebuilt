package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

const (
	wails = "github.com/wailsapp/wails/v2/cmd/wails@v2.17.4" // same version as in apps/desktop/go.mod
	nfpm  = "github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.49.2"
)

// buildDesktop builds the app for this OS and CPU into apps/desktop/build/bin and packs it into apps/desktop/dist:
// Linux .tar.gz, .deb and .rpm; macOS .dmg; Windows NSIS installer.
func buildDesktop(root string, appOnly, skipClient bool) error {
	if !skipClient {
		if err := buildClient(root, ""); err != nil {
			return err
		}
	}
	desktop := filepath.Join(root, "apps/desktop")
	bin, dist := filepath.Join(desktop, "build/bin"), filepath.Join(desktop, "dist")
	version, err := desktopVersion(desktop)
	if err != nil {
		return err
	}

	// The game files, in the layout the server expects.
	if err := os.RemoveAll(bin); err != nil {
		return err
	}
	workspace := filepath.Join(bin, "workspace")
	for _, part := range []string{"assets", "apps/client/dist"} {
		if err := os.CopyFS(filepath.Join(workspace, part), os.DirFS(filepath.Join(root, part))); err != nil {
			return err
		}
	}
	const icon = "apps/desktop/assets/window-icon.ico" // served as favicon
	data, err := os.ReadFile(filepath.Join(root, icon))
	if err != nil {
		return err
	}
	if err := write(filepath.Join(workspace, icon), data); err != nil {
		return err
	}

	args := []string{"run", wails, "build", "-s", "-m", "-trimpath", "-skipbindings"}
	switch runtime.GOOS {
	case "linux":
		args = append(args, "-tags", "webkit2_41")
	case "windows":
		args = append(args, "-nsis", "-installscope", "user")
	}
	if err := command(desktop, nil, "go", args...); err != nil {
		return err
	}
	app := filepath.Join(bin, "Millionaire City.app")
	if runtime.GOOS == "darwin" {
		if err := os.Rename(workspace, filepath.Join(app, "Contents/Resources/workspace")); err != nil {
			return err
		}
		// Ad hoc signature: Apple silicon refuses unsigned programs.
		if err := command(desktop, nil, "codesign", "--force", "--deep", "--sign", "-", app); err != nil {
			return err
		}
	}
	if appOnly {
		return nil
	}

	if err := errors.Join(os.RemoveAll(dist), os.MkdirAll(dist, 0o755)); err != nil {
		return err
	}
	name := "millionaire-city-" + version
	switch runtime.GOOS {
	case "darwin":
		return command(desktop, nil, "hdiutil", "create", "-volname", "Millionaire City", "-srcfolder", app, "-ov", "-format", "UDZO",
			filepath.Join(dist, fmt.Sprintf("%s-macos-%s.dmg", name, runtime.GOARCH)))
	case "windows":
		installers, err := filepath.Glob(filepath.Join(bin, "*-installer.exe"))
		if err != nil || len(installers) != 1 {
			return fmt.Errorf("expected one installer in %s, found %v", bin, installers)
		}
		return os.Rename(installers[0], filepath.Join(dist, fmt.Sprintf("%s-windows-%s-setup.exe", name, runtime.GOARCH)))
	}
	archive := filepath.Join(dist, fmt.Sprintf("%s-linux-%s.tar.gz", name, runtime.GOARCH))
	if err := command(desktop, nil, "tar", "-czf", archive, "--transform", "s,^\\.,"+name+",", "-C", bin, "."); err != nil {
		return err
	}
	for _, kind := range []string{"deb", "rpm"} {
		env := []string{"VERSION=" + version, "NFPM_ARCH=" + runtime.GOARCH}
		if err := command(desktop, env, "go", "run", nfpm, "package", "--config", "build/linux/nfpm.yaml", "--packager", kind, "--target", dist); err != nil {
			return err
		}
	}
	return nil
}

func desktopVersion(desktop string) (string, error) {
	data, err := os.ReadFile(filepath.Join(desktop, "wails.json"))
	if err != nil {
		return "", err
	}
	var config struct {
		Info struct {
			ProductVersion string `json:"productVersion"`
		} `json:"info"`
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return "", fmt.Errorf("wails.json: %w", err)
	}
	if config.Info.ProductVersion == "" {
		return "", errors.New("wails.json has no info.productVersion")
	}
	return config.Info.ProductVersion, nil
}
