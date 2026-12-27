// SPDX-License-Identifier: AGPL-3.0-only

// Package secretref lets a stored connection string refer to a secret that
// lives outside the FinDiff database, e.g. a password injected by Docker/
// Kubernetes secrets or a vault agent:
//
//	postgres://app:${file:db_password}@db:5432/app
//	postgres://app:${env:FINDIFF_SECRET_APP_PW}@db:5432/app
//
// References are resolved when a connection is opened, so the secret itself is
// never written to FinDiff's store, and rotating it needs no edit in FinDiff.
//
// Because connection strings are user-supplied, resolution is deliberately
// narrow — otherwise an editor could point a reference at FINDIFF_MASTER_KEY or
// /etc/passwd and read it back through a connection error:
//   - ${env:NAME} only resolves variables named FINDIFF_SECRET_*.
//   - ${file:NAME} only resolves a plain file name inside the secrets directory
//     (FINDIFF_SECRETS_DIR, default /run/secrets); path separators and ".." are
//     rejected, and symlinks leaving the directory are not followed.
package secretref

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	EnvPrefix         = "FINDIFF_SECRET_"
	DefaultSecretsDir = "/run/secrets"
)

var refPattern = regexp.MustCompile(`\$\{(env|file):([^}]*)\}`)

// urlCredentials matches the start of a URL up to the end of its user:password part.
var urlCredentials = regexp.MustCompile(`^[a-z][a-z0-9+.-]*://(?:\$\{(?:env|file):[^}]*\}|[^/?#@$]|\$)*@`)

// escapeCredential makes a secret safe inside a URL. Generated passwords often hold characters
// such as / or @ that would cut the URL short. A value that already works as it is, including
// one the user has escaped by hand, stays unchanged.
func escapeCredential(v string) string {
	if !strings.ContainsAny(v, "/?#@[]: \"<>\\^`{|}") {
		if _, err := url.PathUnescape(v); err == nil {
			return v
		}
	}
	return strings.TrimPrefix(url.UserPassword("", v).String(), ":")
}

// Has reports whether s contains any reference.
func Has(s string) bool { return refPattern.MatchString(s) }

// Resolve substitutes every reference in s. The error never contains a secret
// value, only the reference name.
func Resolve(s string) (string, error) {
	if !Has(s) {
		return s, nil
	}
	var firstErr error
	inCredentials := urlCredentials.FindString(s)
	at := 0 // how far into s the references seen so far reach
	out := refPattern.ReplaceAllStringFunc(s, func(m string) string {
		if firstErr != nil {
			return m
		}
		at += strings.Index(s[at:], m) + len(m)
		sub := refPattern.FindStringSubmatch(m)
		kind, name := sub[1], sub[2]
		var (
			val string
			err error
		)
		switch kind {
		case "env":
			val, err = resolveEnv(name)
		case "file":
			val, err = resolveFile(name)
		}
		if err != nil {
			firstErr = err
			return m
		}
		if at <= len(inCredentials) {
			return escapeCredential(val)
		}
		return val
	})
	if firstErr != nil {
		return "", firstErr
	}
	return out, nil
}

func resolveEnv(name string) (string, error) {
	if !strings.HasPrefix(name, EnvPrefix) {
		return "", fmt.Errorf("secret reference ${env:%s} is not allowed: variable name must start with %s", name, EnvPrefix)
	}
	v, ok := os.LookupEnv(name)
	if !ok {
		return "", fmt.Errorf("secret reference ${env:%s}: variable is not set", name)
	}
	return v, nil
}

func secretsDir() string {
	if d := os.Getenv("FINDIFF_SECRETS_DIR"); d != "" {
		return d
	}
	return DefaultSecretsDir
}

func resolveFile(name string) (string, error) {
	if name == "" || name != filepath.Base(name) || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("secret reference ${file:%s} is not allowed: use a plain file name inside the secrets directory", name)
	}
	dir, err := filepath.EvalSymlinks(secretsDir())
	if err != nil {
		return "", fmt.Errorf("secret reference ${file:%s}: secrets directory unavailable", name)
	}
	full, err := filepath.EvalSymlinks(filepath.Join(dir, name))
	if err != nil {
		return "", fmt.Errorf("secret reference ${file:%s}: file not found", name)
	}
	// Kubernetes mounts secrets as symlinks into ..data/, which stay inside dir;
	// anything resolving outside it is refused.
	if rel, err := filepath.Rel(dir, full); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("secret reference ${file:%s} resolves outside the secrets directory", name)
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return "", fmt.Errorf("secret reference ${file:%s}: cannot read file", name)
	}
	// Secret files conventionally end with a newline that is not part of the value.
	return strings.TrimRight(string(b), "\r\n"), nil
}
