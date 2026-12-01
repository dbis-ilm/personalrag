//go:build windows

package ocr

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// Text recognition on Windows: Windows PowerShell 5.1 (part of Windows 10
// and 11) runs winocr.ps1, which renders the PDF with Windows.Data.Pdf and
// reads the pages with Windows.Media.Ocr. One process reads a whole document.
// Where PowerShell is missing or restricted, or no recognition language is
// installed, available reports false and scanned documents stay "needs OCR".

const createNoWindow = 0x08000000

var probe struct {
	once sync.Once
	res  *winResult
	err  error
}

// probed runs the script once to see which languages are installed.
func probed() (*winResult, error) {
	probe.once.Do(func() {
		probe.res, probe.err = run(context.Background(), "-Probe")
	})
	return probe.res, probe.err
}

func available() bool {
	_, err := probed()
	return err == nil
}

func status() string {
	res, err := probed()
	if err != nil {
		return "not available: " + err.Error()
	}
	return res.status()
}

func recognize(ctx context.Context, path string) ([][]Line, error) {
	// StorageFile.GetFileFromPathAsync wants an absolute path with backslashes.
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	res, err := run(ctx, "-Path", abs, "-MaxPages", strconv.Itoa(MaxPages))
	if err != nil {
		return nil, err
	}
	return res.pages()
}

// powershell finds Windows PowerShell 5.1, not PowerShell 7.
func powershell() (string, error) {
	if root := os.Getenv("SystemRoot"); root != "" {
		p := filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return exec.LookPath("powershell.exe")
}

var script struct {
	once sync.Once
	path string
	err  error
}

// scriptFile writes winocr.ps1 to the temp folder once; the name carries a
// hash of the content, so a changed script never meets an old file.
func scriptFile() (string, error) {
	script.once.Do(func() {
		sum := sha256.Sum256([]byte(winScript))
		p := filepath.Join(os.TempDir(), "personalrag-ocr-"+hex.EncodeToString(sum[:6])+".ps1")
		if old, err := os.ReadFile(p); err == nil && string(old) == winScript {
			script.path = p
			return
		}
		script.err = os.WriteFile(p, []byte(winScript), 0o600)
		script.path = p
	})
	return script.path, script.err
}

// run starts the script with the given arguments and returns its result.
func run(ctx context.Context, args ...string) (*winResult, error) {
	ps, err := powershell()
	if err != nil {
		return nil, fmt.Errorf("Windows PowerShell not found: %w", err)
	}
	file, err := scriptFile()
	if err != nil {
		return nil, fmt.Errorf("cannot write the text recognition script: %w", err)
	}
	out, err := os.CreateTemp("", "personalrag-ocr-*.json")
	if err != nil {
		return nil, err
	}
	out.Close()
	defer os.Remove(out.Name())

	cmd := exec.CommandContext(ctx, ps, append([]string{
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", file, "-Out", out.Name(),
	}, args...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, readErr := os.ReadFile(out.Name())
	if runErr != nil && len(bytes.TrimSpace(data)) == 0 {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 400 {
			msg = msg[:400]
		}
		return nil, fmt.Errorf("PowerShell: %w: %s", runErr, msg)
	}
	if readErr != nil {
		return nil, readErr
	}
	return parseWinResult(data)
}
