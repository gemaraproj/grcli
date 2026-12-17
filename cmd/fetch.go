// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/gemaraproj/go-gemara/bundle"
	"github.com/spf13/viper"

	"github.com/gemaraproj/grcli/internal/cache"
	"github.com/gemaraproj/grcli/internal/hub"
	"github.com/gemaraproj/grcli/internal/registry"
)

// resolveBundle fetches the primary artifact bundle from either a local OCI
// layout (--source) or the remote registry discovered from the hub (--url +
// --repository + --version). It is the shared fetch stage for `unpack` and
// `cat`: both run this identical resolve-and-cache
// pipeline and then diverge only in how they render the returned bundle.
//
// Remote fetches consult the on-disk cache (unless caching is disabled) keyed
// by the same (host, ns, id, version) coordinate reference resolution uses, so
// a primary and a reference to the same artifact share one entry. The cache is
// checked BEFORE hub discovery, so a cache hit needs no network at all
// (served offline). --source reads are local bytes and never cached.
//
// diag receives human-readable cache diagnostics (never artifact content), so a
// caller that emits machine-readable content on stdout — `cat` — must pass a
// separate stream (stderr). `unpack`, whose stdout is already a progress log,
// passes that log writer.
//
// The caller is responsible for having bound flags and suppressed the --url
// default (suppressDefaultURLIfExplicit) before calling.
func resolveBundle(ctx context.Context, v *viper.Viper, diag io.Writer) (b *bundle.Bundle, label string, err error) {
	source := v.GetString(flagSource)
	url := v.GetString(flagURL)
	repository := v.GetString(flagRepository)
	version := v.GetString(flagVersion)

	if version == "" {
		return nil, "", errors.New("--version is required")
	}
	switch {
	case source != "" && repository != "":
		return nil, "", errors.New("--source and --repository are mutually exclusive; use --source for a local bundle or --repository for a remote bundle")
	case source != "" && url != "":
		return nil, "", errors.New("--source is mutually exclusive with --url")
	case source == "" && repository == "":
		if url != "" {
			return nil, "", fmt.Errorf("set --repository <namespace>/<id> to fetch from %s, or --source <directory> to read a local bundle", url)
		}
		return nil, "", errors.New("set --repository <namespace>/<id> with --url <hub-url> to fetch remotely, or --source <directory> to read a local bundle")
	case source == "" && url == "":
		return nil, "", errors.New("--url is required with --repository; alternatively, use --source <directory> for a local bundle")
	}

	if source != "" {
		b, err = registry.UnpackLocal(ctx, source, version)
		if err != nil && version == latestArtifactVersion {
			return nil, source, fmt.Errorf("reading local source at tag %q (local OCI layouts do not resolve the remote latest version; pass --version with a tag present in the layout): %w", version, err)
		}
		return b, source, err
	}

	ns, id := splitRepository(repository)
	if ns == "" || id == "" {
		return nil, "", errors.New("--repository must be in <namespace>/<catalog-id> format")
	}
	if version == latestArtifactVersion {
		version, err = resolveLatestArtifactVersion(ctx, url, repository)
		if err != nil {
			return nil, "", err
		}
		v.Set(flagVersion, version)
	}

	// The latest-version metadata lookup above happens before this point. For a
	// concrete immutable version, consult the cache before registry discovery.
	// The coordinate mirrors reference resolution: host from --url, ns/id from
	// the repository path.
	host := hostOf(url)
	var c *cache.Cache
	if cachingEnabled(v) && host != "" && ns != "" && id != "" {
		if cc, cerr := cache.Open(); cerr != nil {
			fmt.Fprintf(diag, "  ! cache unavailable, fetching without it: %v\n", cerr)
		} else {
			c = cc
		}
	}
	if c != nil {
		if e, found, gerr := c.Get(host, ns, id, version); gerr != nil {
			fmt.Fprintf(diag, "  ! cache: %v (re-fetching)\n", gerr)
		} else if found {
			cached, berr := bundleFromEntry(e)
			if berr != nil {
				fmt.Fprintf(diag, "  ! cache: %v (re-fetching)\n", berr)
			} else {
				// Served from cache; no discovery needed, so label from the
				// requested coordinate rather than the (unqueried) registry host.
				return cached, host + "/" + repository, nil
			}
		}
	}

	// Cache miss: discover the registry, mint a token (the registry requires
	// one even for public reads), and pull.
	d, derr := hub.Discover(ctx, url)
	if derr != nil {
		return nil, "", fmt.Errorf("hub discovery: %w", derr)
	}
	// Keep the advertised scheme: registryHost is the oras dial target and
	// newRemoteRepo derives PlainHTTP from it, so stripping http:// here would
	// force HTTPS against a plain-HTTP zot.
	registryHost := d.RegistryURL
	// Label with the requested hub coordinate — the SAME label a cache hit
	// prints — so repeated runs of one command read identically whether served
	// from cache or the registry. Fall back to the registry host only when the
	// hub host can't be parsed.
	label = host + "/" + repository
	if host == "" {
		label = registry.NormalizeRegistryHost(registryHost) + "/" + repository
	}

	if _, terr := ensureRegistryToken(ctx, url, "", repository, []string{"pull"}); terr != nil {
		return nil, "", fmt.Errorf("fetching registry pull token: %w", terr)
	}
	b, err = registry.UnpackRemote(ctx, registryHost, repository, version)
	if err != nil {
		return nil, "", err
	}
	if c != nil {
		putBundle(c, host, ns, id, version, b, diag)
	}
	return b, label, nil
}

// resolveLatestArtifactVersion translates the user-facing "latest" alias to
// the concrete immutable version the hub currently marks as latest. Registry
// tags are exact OCI references, so passing the alias straight to the registry
// would only work when a literal `latest` tag happened to exist.
func resolveLatestArtifactVersion(ctx context.Context, baseURL, repository string) (string, error) {
	ns, id := splitRepository(repository)
	if ns == "" || id == "" {
		return "", errors.New("--repository must be in <namespace>/<catalog-id> format")
	}
	catalog, err := hub.New(baseURL, "").GetCatalog(ctx, ns, id)
	if err != nil {
		return "", fmt.Errorf("resolving latest version for %s: %w", repository, err)
	}
	if catalog.LatestVersion == "" {
		return "", fmt.Errorf("no published versions found for %s", repository)
	}
	return catalog.LatestVersion, nil
}

// cachingEnabled reports whether the artifact cache should be used: the durable
// cache-enabled preference (default true) AND the absence of the
// per-invocation --no-cache flag. Either one off disables caching.
func cachingEnabled(v *viper.Viper) bool {
	return v.GetBool(flagCacheEnabled) && !v.GetBool(flagNoCache)
}

// bundleFromEntry reconstructs an in-memory bundle from a cache entry. The
// manifest bytes are the JSON writeBundle emits as bundle.json, so unmarshaling
// then re-marshaling reproduces byte-identical output. File.Type and the
// dormant Imports slot are not cached (neither renderer uses Type, and a bundle
// carrying Imports is never cached — see putBundle).
func bundleFromEntry(e *cache.Entry) (*bundle.Bundle, error) {
	// A bundle carries exactly one artifact file. An entry with any other
	// count is a legacy multi-file entry or malformed; returning an error
	// makes the caller treat it as a miss and re-fetch.
	if len(e.Files) != 1 {
		return nil, fmt.Errorf("cached entry holds %d artifact files, want 1", len(e.Files))
	}
	b := &bundle.Bundle{
		Etag:   e.ManifestDigest,
		Source: bundle.File{Name: e.Files[0].Name, Data: e.Files[0].Data},
	}
	if len(e.Manifest) > 0 {
		if err := json.Unmarshal(e.Manifest, &b.Manifest); err != nil {
			return nil, fmt.Errorf("decoding cached manifest: %w", err)
		}
	}
	return b, nil
}

// entryFromBundle builds a cache entry from a pulled bundle plus optional hub
// metadata (license, and the reference source URL). The manifest is stored as
// the exact bytes writeBundle emits as bundle.json, so a round trip reproduces
// byte-identical output. It does not persist anything.
func entryFromBundle(b *bundle.Bundle, license, sourceURL string) (cache.Entry, error) {
	e := cache.Entry{ManifestDigest: b.Etag, License: license, SourceURL: sourceURL}
	for _, f := range artifactFiles(b) {
		e.Files = append(e.Files, cache.File{Name: f.Name, Data: f.Data})
	}
	if !b.Manifest.Empty() {
		mb, err := json.MarshalIndent(b.Manifest, "", "  ")
		if err != nil {
			return cache.Entry{}, fmt.Errorf("encoding manifest: %w", err)
		}
		e.Manifest = mb
	}
	return e, nil
}

// putBundle writes a freshly-pulled primary bundle to the cache. A cache write
// failure is non-fatal (the pull already succeeded). A bundle carrying the
// dormant Imports slot is not cached: the v2 entry format stores Files +
// manifest only, so caching such a bundle would silently drop the
// imports on the next hit — better to leave it uncached and re-pull. A bundle
// with an unnamed Source is not cached either: it would store zero files, which
// bundleFromEntry rejects, so every read would miss.
func putBundle(c *cache.Cache, host, ns, id, version string, b *bundle.Bundle, diag io.Writer) {
	if b.Source.Name == "" {
		fmt.Fprintf(diag, "  ! not caching %s/%s@%s: bundle has no named source artifact\n", ns, id, version)
		return
	}
	if len(b.Imports) > 0 {
		fmt.Fprintf(diag, "  ! not caching %s/%s@%s: bundle carries imports (not stored in cache)\n", ns, id, version)
		return
	}
	e, err := entryFromBundle(b, "", "")
	if err != nil {
		fmt.Fprintf(diag, "  ! cache write skipped (%v)\n", err)
		return
	}
	if err := c.Put(host, ns, id, version, e); err != nil {
		fmt.Fprintf(diag, "  ! cache write failed (continuing): %v\n", err)
	}
}
