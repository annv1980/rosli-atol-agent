package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

// These are the only files the version switch owns. The access file and
// the journal are never copied, recreated or moved with the executable.
const (
	serviceFile  = agent.ServiceName + ".exe"
	previousFile = agent.ServiceName + ".previous"
	versionFile  = agent.ServiceName + ".version"
	imageLimit   = 64 << 20
	// The old binding-only intent format cannot read digest-bound answers.
	journalLayout = "digest-intent-v1"
)

var (
	releaseNumber = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
)

type buildIdentity struct {
	Version         string
	SHA256          string
	Layout          string
	ReceiptContract string
}
type installationVersions struct {
	Active       buildIdentity
	Previous     buildIdentity
	ReturnedFrom string
	ServerProof  string `json:",omitempty"`
}
type versionPlan struct {
	before      installationVersions
	next        buildIdentity
	rollback    bool
	serverProof string
}

func identity(version string, image []byte) buildIdentity {
	return buildIdentity{version, fmt.Sprintf("%x", sha256.Sum256(image)), journalLayout, agent.ReceiptContract}
}
func earlier(a, b string) bool {
	if !releaseNumber.MatchString(a) || !releaseNumber.MatchString(b) {
		return false
	}
	left, right := strings.Split(a, "."), strings.Split(b, ".")
	for i, s := range left {
		x, _ := strconv.Atoi(s)
		y, _ := strconv.Atoi(right[i])
		if x != y {
			return x < y
		}
	}
	return false
}

func fileBytes(dir, name string, limit int64) ([]byte, error) {
	path := filepath.Join(dir, name)
	stat, err := os.Lstat(path)
	if err != nil || !stat.Mode().IsRegular() || stat.Size() < 1 || stat.Size() > limit {
		return nil, incompatibleVersion
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, incompatibleVersion
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != stat.Size() {
		return nil, incompatibleVersion
	}
	return data, nil
}
func installed(dir string) (installationVersions, []byte, error) {
	var state installationVersions
	raw, err := fileBytes(dir, versionFile, 2048)
	if err != nil {
		return state, nil, err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&state) != nil || d.Decode(new(any)) != io.EOF || !releaseNumber.MatchString(state.Active.Version) {
		return state, nil, incompatibleVersion
	}
	current, err := fileBytes(dir, serviceFile, imageLimit)
	if err != nil || identity(state.Active.Version, current) != state.Active {
		return state, nil, incompatibleVersion
	}
	return state, current, nil
}
func planVersion(dir, version string, image []byte) (versionPlan, error) {
	state, _, err := installed(dir)
	if err != nil || len(image) == 0 || len(image) > imageLimit {
		return versionPlan{}, incompatibleVersion
	}
	offered := identity(version, image)
	if earlier(state.Active.Version, version) && state.Active.SHA256 != offered.SHA256 {
		return versionPlan{before: state, next: offered}, nil
	}
	if state.Active == offered && earlier(state.Previous.Version, version) {
		previous, err := fileBytes(dir, previousFile, imageLimit)
		if err == nil && identity(state.Previous.Version, previous) == state.Previous {
			return versionPlan{before: state, next: state.Previous, rollback: true}, nil
		}
	}
	return versionPlan{}, incompatibleVersion
}
func saveFile(dir, name string, data []byte) error {
	f, err := os.CreateTemp(dir, ".rosli-change-*")
	if err != nil {
		return err
	}
	path := f.Name()
	defer os.Remove(path)
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(path, filepath.Join(dir, name))
}
func saveVersions(dir string, state installationVersions) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return saveFile(dir, versionFile, data)
}

// Called only with the installation locked and the original service stopped.
// An ambiguous change never triggers another replacement or an automatic rollback.
func (p versionPlan) apply(dir string, image []byte) error {
	state, current, err := installed(dir)
	if err != nil || state != p.before {
		return incompatibleVersion
	}
	next := installationVersions{Active: p.next, ServerProof: p.serverProof}
	if p.rollback {
		if identity(state.Active.Version, image) != state.Active || p.next != state.Previous {
			return incompatibleVersion
		}
		image, err = fileBytes(dir, previousFile, imageLimit)
		next.ReturnedFrom = state.Active.SHA256
	} else {
		next.Previous = state.Active
	}
	if err != nil || identity(p.next.Version, image) != p.next {
		return incompatibleVersion
	}
	if !p.rollback {
		if saveFile(dir, previousFile, current) != nil {
			return changeUnknown
		}
		backup, readErr := fileBytes(dir, previousFile, imageLimit)
		if readErr != nil || !bytes.Equal(backup, current) {
			return changeUnknown
		}
	}
	if saveFile(dir, serviceFile, image) != nil || saveVersions(dir, next) != nil {
		return changeUnknown
	}
	after, _, err := installed(dir)
	if err != nil || after != next {
		return changeUnknown
	}
	return nil
}
