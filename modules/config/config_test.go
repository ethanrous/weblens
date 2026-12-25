package config_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The configuration is loaded when the process starts, so this starts the test binary again.
func TestUnreadableEnvFile(t *testing.T) {
	envPath := filepath.Join(t.TempDir(), ".env")
	require.NoError(t, os.WriteFile(envPath, []byte("not-a-name\nWEBLENS_JWT_SECRET=secret-value\n"), 0o600))

	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^$")

	cmd.Env = append(os.Environ(), "WEBLENS_ENV_PATH="+envPath)

	output, err := cmd.CombinedOutput()
	require.NoError(t, err)
	assert.Contains(t, string(output), envPath)
	assert.NotContains(t, string(output), "secret-value")
}
