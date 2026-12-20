package compatphase

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

//go:embed action.yml
var actionYAML []byte

// Testcontainers probes other processes during package initialization. Check the build
// graph without starting the binaries: runner security can kill the job before TestMain.
func TestCompatBinariesDoNotImportTestcontainers(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "-test", "./pkg/tests/compat/...")
	cmd.Dir = "../../.."
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	const testcontainers = "github.com/testcontainers/testcontainers-go"
	for _, pkg := range strings.Split(string(out), "\n") {
		if pkg == testcontainers || strings.HasPrefix(pkg, testcontainers+"/") {
			t.Fatalf("compat test binaries must not import %s", pkg)
		}
	}
}

func TestResolveOlderVersion(t *testing.T) {
	workflow, err := os.ReadFile("../../workflows/run-compat-tests.yml")
	require.NoError(t, err)
	var spec struct {
		Jobs map[string]struct {
			Steps []struct {
				ID  string
				Run string
			}
		}
	}
	require.NoError(t, yaml.Unmarshal(workflow, &spec))
	var resolver string
	for _, step := range spec.Jobs["compat"].Steps {
		if step.ID == "old" {
			resolver = step.Run
		}
	}
	require.NotEmpty(t, resolver)

	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "git"), []byte(`#!/usr/bin/env bash
set -euo pipefail
pattern="${!#}"
tags="$OSS_TAGS"
if [[ "${@: -2:1}" == "https://github.com/grafana/grafana-enterprise.git" ]]; then
  [[ -n "${COMPAT_ENTERPRISE_AUTH:-}" ]]
  if [[ "$ENTERPRISE_ERROR" == true ]]; then
    echo "Enterprise tag lookup failed" >&2
    exit 128
  fi
  tags="$ENTERPRISE_TAGS"
fi
for tag in $tags; do
  ref="refs/tags/$tag"
  if [[ "$ref" == $pattern ]]; then
    printf '%040d\t%s\n' 1 "$ref"
  fi
done
`), 0o750))

	for _, tc := range []struct {
		name            string
		version         string
		edition         string
		ossTags         string
		enterpriseTags  string
		enterpriseError bool
		want            string
	}{
		{
			name: "Enterprise selects the newest common stable tag", version: "14.0.0-pre", edition: "enterprise",
			ossTags: "v13.4.9 v13.4.11 v13.4.10", enterpriseTags: "v13.4.10 v13.4.12 v13.4.9",
			want: "v13.4.10",
		},
		{
			name: "Enterprise keeps the release branch while the tag is missing", version: "14.0.0-pre", edition: "enterprise",
			ossTags: "v13.4.0 v13.3.3", enterpriseTags: "v13.3.3 v13.4.0-rc1",
			want: "release-13.4.0",
		},
		{
			name: "Enterprise uses the release branch during the branch-off", version: "13.4.0-pre", edition: "enterprise",
			ossTags: "v13.3.3 v13.4.0-rc1", enterpriseTags: "v13.3.3 v13.4.0-rc1",
			want: "release-13.4.0",
		},
		{
			name: "OSS can use its stable tag immediately", version: "14.0.0-pre", edition: "oss",
			ossTags: "v13.4.0 v13.4.1-rc1", enterpriseError: true,
			want: "v13.4.0",
		},
		{
			name: "Enterprise lookup errors fail the resolver", version: "14.0.0-pre", edition: "enterprise",
			ossTags: "v13.4.0", enterpriseError: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			refFile := filepath.Join(dir, "output")
			require.NoError(t, os.WriteFile(filepath.Join(dir, "package.json"), fmt.Appendf(nil, `{"version":%q}`, tc.version), 0o600))
			cmd := exec.CommandContext(t.Context(), "bash", "--noprofile", "--norc")
			cmd.Dir = dir
			cmd.Stdin = strings.NewReader(resolver)
			cmd.Env = append(os.Environ(),
				"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
				"GITHUB_ENV="+filepath.Join(dir, "env"),
				"GITHUB_OUTPUT="+refFile,
				"GITHUB_WORKSPACE="+dir,
				"RUNNER_TEMP="+dir,
				"MIN_OLD_VERSION=v13.4.0",
				"REPO_URL=https://github.com/grafana/grafana",
				"OLD_REF=",
				"EDITION="+tc.edition,
				"ENTERPRISE_TOKEN=fixture-token",
				"OSS_TAGS="+tc.ossTags,
				"ENTERPRISE_TAGS="+tc.enterpriseTags,
				fmt.Sprintf("ENTERPRISE_ERROR=%t", tc.enterpriseError),
			)
			output, err := cmd.CombinedOutput()
			if tc.want == "" {
				require.Error(t, err, "%s", output)
				require.Contains(t, string(output), "Enterprise tag lookup failed")
				require.NoFileExists(t, refFile)
				return
			}
			require.NoError(t, err, "%s", output)
			ref, err := os.ReadFile(refFile)
			require.NoError(t, err)
			require.Equal(t, "ref="+tc.want+"\n", string(ref))
		})
	}
}

func TestPhaseRunner(t *testing.T) {
	var action struct {
		Runs struct {
			Steps []struct {
				Run string
			}
		}
	}
	require.NoError(t, yaml.Unmarshal(actionYAML, &action))
	require.Len(t, action.Runs.Steps, 1)
	require.NotEmpty(t, action.Runs.Steps[0].Run)

	work := t.TempDir()
	checkout := filepath.Join(work, "checkout")
	binaries := filepath.Join(work, "bin")
	require.NoError(t, os.MkdirAll(filepath.Join(checkout, "pkg", "tests", "compat", "smoke"), 0o750))
	require.NoError(t, os.Mkdir(binaries, 0o750))

	build := exec.CommandContext(t.Context(), "go", "test", "-c", "-o", filepath.Join(binaries, "smoke.test"), "testdata/fixture_test.go")
	output, err := build.CombinedOutput()
	require.NoError(t, err, "%s", output)
	older := filepath.Join(work, "older")
	require.NoError(t, os.Mkdir(older, 0o750))
	binary, err := os.ReadFile(filepath.Join(binaries, "smoke.test"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(older, "smoke.test"), binary, 0o750))

	for _, tc := range []struct {
		name           string
		ownership      string
		distinctBinary bool
	}{
		{name: "pass"},
		{name: "distinct-binaries", distinctBinary: true},
		{name: "post-pass-failure", ownership: "package owned by @example/compat"},
		{name: "unknown-owner", ownership: "owners unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			summary := filepath.Join(dir, "summary.md")
			log := filepath.Join(dir, "phase.log")
			require.NoError(t, os.WriteFile(summary, nil, 0o600))
			newerCheckout, newerBinaries, olderBinaries := checkout, binaries, binaries
			scenario, sameBuild := tc.name, "1"
			if tc.distinctBinary {
				newerBinaries = t.TempDir()
				olderBinaries, scenario, sameBuild = older, "pass", "0"
				newerCheckout = filepath.Join(dir, "newer-checkout")
				require.NoError(t, os.MkdirAll(filepath.Join(newerCheckout, "pkg", "tests", "compat", "unifiedstorage"), 0o750))
				require.NoError(t, os.WriteFile(filepath.Join(newerBinaries, "smoke.test"), binary, 0o750))
				require.NoError(t, os.WriteFile(filepath.Join(newerBinaries, "unifiedstorage.test"), binary, 0o750))
			}

			// Match the Bash options GitHub Actions uses for the inline step.
			cmd := exec.CommandContext(t.Context(), "bash", "--noprofile", "--norc", "-eo", "pipefail")
			cmd.Stdin = strings.NewReader(action.Runs.Steps[0].Run)
			cmd.Env = append(os.Environ(),
				"CHECKOUT="+checkout,
				"NEWER_CHECKOUT="+newerCheckout,
				"NEWER_BINARIES="+newerBinaries,
				"OLDER_BINARIES="+olderBinaries,
				"GRAFANA_COMPAT_ROLE=older",
				"TEST=TestCompatSetup",
				"COMPAT_TEST_SCENARIO="+scenario,
				"GRAFANA_COMPAT_DIR="+filepath.Join(dir, tc.name),
				"GITHUB_STEP_SUMMARY="+summary,
				"LOG="+log,
			)
			output, runErr := cmd.CombinedOutput()
			require.Contains(t, string(output), "--- PASS: TestCompatSetup")
			smokeOutput := phaseOutput(t, filepath.Join(dir, "phase-smoke.json"))
			require.Contains(t, smokeOutput, "same build="+sameBuild+" role=older")
			if tc.distinctBinary {
				olderSmoke, err := filepath.EvalSymlinks(filepath.Join(olderBinaries, "smoke.test"))
				require.NoError(t, err)
				require.Contains(t, smokeOutput, "executable="+olderSmoke+"\n")

				newerOnlyOutput := phaseOutput(t, filepath.Join(dir, "phase-unifiedstorage.json"))
				require.Contains(t, newerOnlyOutput, "same build=1 role=newer")
				require.Contains(t, newerOnlyOutput, filepath.Join("newer-checkout", "pkg", "tests", "compat", "unifiedstorage"))
				newerOnly, err := filepath.EvalSymlinks(filepath.Join(newerBinaries, "unifiedstorage.test"))
				require.NoError(t, err)
				require.Contains(t, newerOnlyOutput, "executable="+newerOnly+"\n")
			}
			written, err := os.ReadFile(summary)
			require.NoError(t, err)
			if tc.ownership == "" {
				require.NoError(t, runErr, "%s", output)
				require.Empty(t, written)
				return
			}

			var exitErr *exec.ExitError
			require.ErrorAs(t, runErr, &exitErr, "%s", output)
			require.Equal(t, 1, exitErr.ExitCode(), "%s", output)
			row := fmt.Sprintf("- `smoke/TestCompatSetup` (older, %s) failed, %s\n", tc.name, tc.ownership)
			require.Equal(t, row, string(written))
			require.Contains(t, string(output), row)
			phaseLog, err := os.ReadFile(log)
			require.NoError(t, err)
			require.Contains(t, string(phaseLog), row)
			if tc.name == "unknown-owner" {
				require.Contains(t, string(output), "fixture: no CODEOWNERS entry")
				require.Contains(t, string(output), "::warning::Could not resolve package owners for smoke")
			}
		})
	}
}

func phaseOutput(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var output strings.Builder
	for line := range bytes.Lines(data) {
		var event struct{ Output string }
		require.NoError(t, json.Unmarshal(line, &event))
		output.WriteString(event.Output)
	}
	return output.String()
}
