package main

// Update check: asks GitHub for the latest release of the project and
// compares it with the running version. Only ever started by the user (button
// in the About box); the app makes no background requests.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const latestReleaseAPI = "https://api.github.com/repos/dbis-ilm/personalrag/releases/latest"

// UpdateInfo is the result of an update check.
type UpdateInfo struct {
	Available bool   `json:"available"`
	Current   string `json:"current"`
	Latest    string `json:"latest"`
}

// CheckUpdate asks GitHub whether a newer release than the running version
// exists. The release page opens through OpenRepository("releases/latest").
func (s *AppService) CheckUpdate() (UpdateInfo, error) {
	ctx, cancel := context.WithTimeout(s.appCtx, 10*time.Second)
	defer cancel()
	return checkUpdate(ctx, http.DefaultClient, latestReleaseAPI, version)
}

func checkUpdate(ctx context.Context, c *http.Client, api, current string) (UpdateInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api, nil)
	if err != nil {
		return UpdateInfo{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "PersonalRAG")
	resp, err := c.Do(req)
	if err != nil {
		return UpdateInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return UpdateInfo{}, fmt.Errorf("GitHub: %s", resp.Status)
	}
	var rel struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 1<<20)).Decode(&rel); err != nil {
		return UpdateInfo{}, err
	}
	latest := strings.TrimPrefix(rel.Tag, "v")
	if _, ok := parseVersion(latest); !ok {
		return UpdateInfo{}, fmt.Errorf("unexpected release tag %q", rel.Tag)
	}
	return UpdateInfo{Available: newerVersion(latest, current), Current: current, Latest: latest}, nil
}

type semver struct {
	core [3]int
	pre  string
}

// parseVersion reads "1.2.3" or "1.2.3-dev" (with or without a leading "v").
func parseVersion(v string) (semver, bool) {
	v = strings.TrimPrefix(v, "v")
	v, _, _ = strings.Cut(v, "+")
	core, pre, _ := strings.Cut(v, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return semver{}, false
	}
	out := semver{pre: pre}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return semver{}, false
		}
		out.core[i] = n
	}
	return out, true
}

// newerVersion reports whether latest is a later version than current. A
// pre-release ("0.3.0-dev") precedes its release. Unparsable versions are
// never newer.
func newerVersion(latest, current string) bool {
	l, ok1 := parseVersion(latest)
	c, ok2 := parseVersion(current)
	if !ok1 || !ok2 {
		return false
	}
	for i := range l.core {
		if l.core[i] != c.core[i] {
			return l.core[i] > c.core[i]
		}
	}
	return c.pre != "" && l.pre == ""
}
