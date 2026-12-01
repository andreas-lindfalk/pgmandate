package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// cleanPlatform clears what these tests read, so a variable exported in the
// shell that runs them never decides the answer.
func cleanPlatform(t *testing.T) {
	t.Helper()
	for _, name := range []string{"PORT", "K_SERVICE", "MANDATE_HTTP_ADDR", "MANDATE_PUBLIC_URL", "MANDATE_CLIENT_IP_HOPS", "MANDATE_LOG_FORMAT"} {
		t.Setenv(name, "")
	}
}

// On Cloud Run, which names the port, the server listens on it on every
// interface, unless MANDATE_HTTP_ADDR says otherwise. A PORT anywhere else,
// as left in a developer's shell, changes nothing.
func TestCloudRunsPortIsRead(t *testing.T) {
	cleanPlatform(t)
	t.Setenv("PORT", "3000")
	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1:8585", cfg.httpAddr, "not on Cloud Run: the local default stands")

	t.Setenv("K_SERVICE", "pgmandate")
	t.Setenv("PORT", "8080")
	_, err = loadConfig()
	require.ErrorContains(t, err, "set MANDATE_PUBLIC_URL to the https address", "on Cloud Run, links and cookies need the real address")
	t.Setenv("MANDATE_PUBLIC_URL", "http://mandate.example")
	_, err = loadConfig()
	require.ErrorContains(t, err, "https", "and an https one")
	t.Setenv("MANDATE_PUBLIC_URL", "https://mandate.example")
	cfg, err = loadConfig()
	require.NoError(t, err)
	require.Equal(t, ":8080", cfg.httpAddr)
	require.False(t, loopback(cfg.httpAddr), "so dev login and the default password are refused there")

	t.Setenv("PORT", "+8080")
	cfg, err = loadConfig()
	require.NoError(t, err)
	require.Equal(t, ":8080", cfg.httpAddr, "the number as it is, whatever its spelling")

	t.Setenv("MANDATE_HTTP_ADDR", "127.0.0.1:9000")
	cfg, err = loadConfig()
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1:9000", cfg.httpAddr, "MANDATE_HTTP_ADDR still decides")

	t.Setenv("MANDATE_HTTP_ADDR", "")
	t.Setenv("PORT", "eighty")
	_, err = loadConfig()
	require.ErrorContains(t, err, "PORT is a port number")
}

func TestTheClientAddressHopsAreChecked(t *testing.T) {
	cleanPlatform(t)
	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Equal(t, 1, cfg.clientIpHops, "one by default: the last entry")
	t.Setenv("MANDATE_CLIENT_IP_HOPS", "2")
	cfg, err = loadConfig()
	require.NoError(t, err)
	require.Equal(t, 2, cfg.clientIpHops)
	for _, bad := range []string{"0", "11", "two"} {
		t.Setenv("MANDATE_CLIENT_IP_HOPS", bad)
		_, err = loadConfig()
		require.ErrorContains(t, err, "MANDATE_CLIENT_IP_HOPS", bad)
	}
}

// JSON logs carry severity and message, the keys Cloud Logging reads, and an
// error carries the type Error Reporting picks it up by.
func TestLogsAsJson(t *testing.T) {
	cleanPlatform(t)
	cfg, err := loadConfig()
	require.NoError(t, err)
	require.False(t, cfg.logJson, "text by default")
	t.Setenv("MANDATE_LOG_FORMAT", "json")
	cfg, err = loadConfig()
	require.NoError(t, err)
	require.True(t, cfg.logJson)
	t.Setenv("MANDATE_LOG_FORMAT", "yaml")
	_, err = loadConfig()
	require.ErrorContains(t, err, "MANDATE_LOG_FORMAT is text or json")

	var out bytes.Buffer
	logger := slog.New(jsonLogs(&out, slog.LevelInfo)).With("component", "deliveries")
	logger.Warn("a delivery ended unknown", "delivery", "d-1")
	logger.Debug("not written")
	var line map[string]any
	require.NoError(t, json.Unmarshal(out.Bytes(), &line))
	require.Equal(t, "WARNING", line["severity"])
	require.Equal(t, "a delivery ended unknown", line["message"])
	require.Equal(t, "d-1", line["delivery"])
	require.Equal(t, "deliveries", line["component"])
	require.Contains(t, line, "time")
	require.NotContains(t, line, "level")
	require.NotContains(t, line, "msg")
	require.NotContains(t, line, "@type", "a warning is not an error")
	out.Reset()
	logger.Error("failed")
	line = map[string]any{}
	require.NoError(t, json.Unmarshal(out.Bytes(), &line))
	require.Equal(t, "ERROR", line["severity"])
	require.Equal(t, reportedErrorEvent, line["@type"])
	require.Equal(t, "deliveries", line["component"], "attributes given before are kept")
}

// The demo logs only warnings and errors, in the format asked for: JSON when
// MANDATE_LOG_FORMAT says so, as every other command does from info up.
func TestTheDemosQuietLogsKeepTheFormat(t *testing.T) {
	before := slog.Default()
	defer slog.SetDefault(before)
	quietLogs(true)
	_, isJson := slog.Default().Handler().(errorReporting)
	require.True(t, isJson, "JSON, as asked for")
	require.False(t, slog.Default().Enabled(context.Background(), slog.LevelInfo), "warnings and errors only")
	require.True(t, slog.Default().Enabled(context.Background(), slog.LevelWarn))
	quietLogs(false)
	_, isJson = slog.Default().Handler().(errorReporting)
	require.False(t, isJson, "text otherwise")
}

// migrate creates the app role with the repository's default password only
// on a database on this machine; beyond it, anything that can reach the
// database could sign in with it.
func TestTheDefaultPasswordOnlyOnThisMachine(t *testing.T) {
	for url, local := range map[string]bool{
		"postgres://o:p@localhost:5432/m":                  true,
		"postgres://o:p@127.0.0.1:5432/m":                  true,
		"postgres://o:p@[::1]:5432/m":                      true,
		"host=/cloudsql/project:region:db user=o dbname=m": true,
		"postgres://o:p@10.0.0.5:5432/m":                   false,
		"postgres://o:p@db.internal:5432/m":                false,
	} {
		got, err := ownerOnThisMachine(url)
		require.NoError(t, err, url)
		require.Equal(t, local, got, url)
	}
	cleanPlatform(t)
	t.Setenv("MANDATE_DATABASE_URL", "postgres://o:p@10.0.0.5:5432/m")
	t.Setenv("MANDATE_APP_PASSWORD", "a-real-one")
	cfg, err := loadConfig()
	require.NoError(t, err)
	require.NoError(t, refuseDefaultPasswordBeyondLoopback(context.Background(), cfg), "a password given: nothing to refuse, and nothing to connect to")
}

// With JSON logs, the reason a command stopped is one JSON line at ERROR,
// not lines of plain text that reach cloud logging without a severity.
func TestAFatalErrorIsOneJsonLine(t *testing.T) {
	var out bytes.Buffer
	reportFatal(&out, true, errors.New("connect: refused\nand a second line"))
	lines := bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n"))
	require.Len(t, lines, 1, "one entry, whatever the error holds")
	var line map[string]any
	require.NoError(t, json.Unmarshal(lines[0], &line))
	require.Equal(t, "ERROR", line["severity"])
	require.Equal(t, "pgmandate stopped: connect: refused\nand a second line", line["message"])
	require.Equal(t, reportedErrorEvent, line["@type"])
	out.Reset()
	reportFatal(&out, false, errors.New("refused"))
	require.Equal(t, "error: refused\n", out.String())
}

// On Cloud Run, which kills a container ten seconds after asking it to
// stop, the whole stop fits well inside that; elsewhere it takes its time.
func TestAStopFitsCloudRunsTenSeconds(t *testing.T) {
	requests, server, queue := shutdownWaits(config{onCloudRun: true})
	require.Less(t, requests, server)
	require.LessOrEqual(t, server+queue, 8*time.Second)
	_, server, queue = shutdownWaits(config{})
	require.Equal(t, 15*time.Second, server)
	require.Equal(t, 30*time.Second, queue)

	cleanPlatform(t)
	cfg, err := loadConfig()
	require.NoError(t, err)
	require.False(t, cfg.onCloudRun)
	t.Setenv("K_SERVICE", "pgmandate")
	t.Setenv("MANDATE_PUBLIC_URL", "https://mandate.example")
	cfg, err = loadConfig()
	require.NoError(t, err)
	require.True(t, cfg.onCloudRun)
}
