// Command build produces Lumistar.exe, Lumistar-Setup.exe and SHA256SUMS.txt.
//
// Run it from the repository root:
//
//	go run ./tools/build
//
// Two tools must be on PATH, or set through environment variables:
//
//	WINDRES   MinGW-w64 resource compiler (default "windres")
//	MAKENSIS  NSIS compiler (default "makensis")
//
// Go compiles the program for windows/amd64 itself.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
)

const (
	programExe   = "Lumistar.exe"
	installerExe = "Lumistar-Setup.exe"
	sumsFile     = "SHA256SUMS.txt"
	resourceFile = "rsrc_windows_amd64.syso"
)

func main() {
	if err := build(); err != nil {
		fmt.Fprintln(os.Stderr, "build:", err)
		os.Exit(1)
	}
	fmt.Println("built", programExe, installerExe, sumsFile)
}

func build() error {
	if _, err := os.Stat("go.mod"); err != nil {
		return errors.New("run this tool from the repository root")
	}

	if err := run(exec.Command(envOr("WINDRES", "windres"), "-O", "coff", "-i", "app.rc", "-o", resourceFile)); err != nil {
		return fmt.Errorf("compiling app.rc: %w", err)
	}

	goBuild := exec.Command("go", "build", "-trimpath", "-ldflags", "-H windowsgui -s -w", "-o", programExe, ".")
	goBuild.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0")
	if err := run(goBuild); err != nil {
		return fmt.Errorf("compiling the program: %w", err)
	}

	// The installer ships SHA256SUMS.txt for the program, so it must exist before makensis runs.
	if err := writeSums(programExe); err != nil {
		return err
	}

	if err := run(exec.Command(envOr("MAKENSIS", "makensis"), "-V1", "installer.nsi")); err != nil {
		return fmt.Errorf("building the installer: %w", err)
	}

	// The release file lists both binaries.
	return writeSums(programExe, installerExe)
}

// writeSums writes the SHA-256 values in the format sha256sum uses, so users can check downloads.
func writeSums(names ...string) error {
	var out []byte
	for _, name := range names {
		sum, err := sha256File(name)
		if err != nil {
			return err
		}
		out = append(out, fmt.Sprintf("%s  %s\n", sum, name)...)
	}
	return os.WriteFile(sumsFile, out, 0o644)
}

func sha256File(name string) (string, error) {
	file, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func run(cmd *exec.Cmd) error {
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
