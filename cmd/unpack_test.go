// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gemaraproj/go-gemara/bundle"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

// TestPlanUnpackVerify pins the pre-network gating decision: remote
// unpack verifies by default, --no-verify opts out, and a local --source layout
// can never be verified (and that reason wins even when --no-verify is also set).
func TestPlanUnpackVerify(t *testing.T) {
	cases := []struct {
		name     string
		source   string
		noVerify bool
		want     unpackVerifyPlan
	}{
		{"remote default verifies", "", false, unpackVerify},
		{"no-verify opts out", "", true, unpackSkipNoVerify},
		{"source cannot be verified", "./layout", false, unpackSkipSource},
		{"source wins over no-verify", "./layout", true, unpackSkipSource},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := planUnpackVerify(tc.source, tc.noVerify); got != tc.want {
				t.Fatalf("planUnpackVerify(%q, %v) = %d, want %d", tc.source, tc.noVerify, got, tc.want)
			}
		})
	}
}

// TestUnpackReusesVerifyTrustFlags confirms unpack registers the keyless trust
// flags it shares with `grcli verify`, so an unpack can assert its own identity
// (bypassing the hub) exactly as verify does. A missing flag here would make
// verifyBeforeUnpack silently fall back to zero-flag mode and ignore the
// caller's asserted identity.
func TestUnpackReusesVerifyTrustFlags(t *testing.T) {
	cmd := newUnpackCmd(viper.New())
	for _, name := range []string{flagNoVerify, flagCertIdentity, flagCertOIDCIssuer} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("unpack is missing the --%s flag", name)
		}
	}
}

func TestUnpack_LatestVersionResolvesConcreteVersion(t *testing.T) {
	c := tempCache(t)
	workdir := isolatedWorkdir(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/catalogs/acme/controls" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"namespace":"acme","catalog_id":"controls","latest_version":"2.0.0","releases":[]}`)
	}))
	defer srv.Close()

	// resolveBundle must write the resolved concrete version back to viper so
	// downstream verify and reference-license lookups do not see "latest".
	v := viper.New()
	v.Set(flagURL, srv.URL)
	v.Set(flagRepository, "acme/controls")
	v.Set(flagVersion, latestArtifactVersion)
	v.Set(flagNoCache, true)
	_, _, err := resolveBundle(context.Background(), v, io.Discard)
	require.Error(t, err)
	require.Contains(t, err.Error(), "hub discovery")
	require.Equal(t, "2.0.0", v.GetString(flagVersion))

	seed := &bundle.Bundle{
		Source:   bundle.File{Name: "controls.yaml", Data: []byte("id: from-latest\n")},
		Manifest: bundle.Manifest{BundleVersion: "1", GemaraVersion: "0.5.0"},
		Etag:     "sha256:abc",
	}
	putBundle(c, hostOf(srv.URL), "acme", "controls", "2.0.0", seed, io.Discard)
	if _, found, _ := c.Get(hostOf(srv.URL), "acme", "controls", "2.0.0"); !found {
		t.Skip("host:port cache directory names are not supported on this filesystem")
	}

	unpacked := filepath.Join(workdir, "unpacked")
	out := runRoot(t, "unpack", "--url", srv.URL, "--repository", "acme/controls",
		"--version", "latest", "--no-verify", "--output", unpacked)
	require.Contains(t, out, "acme/controls:2.0.0")
	require.NotContains(t, out, ":latest")

	got, err := os.ReadFile(filepath.Join(unpacked, "controls.yaml"))
	require.NoError(t, err)
	require.Equal(t, "id: from-latest\n", string(got))
}
