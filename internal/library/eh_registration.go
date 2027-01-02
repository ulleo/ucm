package library

import (
	"context"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type ehReadProgressKey struct{}

// WithEHReadProgress reports each nonempty block synchronously on the caller's
// goroutine. These are reads of local originals, never bytes from an upload.
func WithEHReadProgress(ctx context.Context, report func(int64)) context.Context {
	return context.WithValue(ctx, ehReadProgressKey{}, report)
}

type ehProgressReader struct {
	ehInspection
	src io.Reader
}

func (r ehProgressReader) Read(p []byte) (int, error) {
	if err := r.err(); err != nil {
		return 0, err
	}
	n, err := r.src.Read(p)
	if report, _ := r.ctx.Value(ehReadProgressKey{}).(func(int64)); n > 0 && report != nil {
		report(int64(n))
	}
	return n, err
}

var ErrEHOriginalChanged = errors.New("仅建档的原件目录或文件已变化，请重新检查。")
var ehManifestDigest = regexp.MustCompile("^[0-9a-f]{64}$")

// Retain the preview's clock boundary throughout preparation and commit.
// Otherwise a fresh file could stop requiring a digest a second later.
func ehRegistrationStamp(identity string, prepared bool) (int64, bool) {
	stamp, remainder, ok := strings.Cut(identity, ".")
	version, digest, full := strings.Cut(remainder, ".")
	if !ok || full != prepared || !ehManifestDigest.MatchString(version) || full && !ehManifestDigest.MatchString(digest) {
		return 0, false
	}
	before, err := strconv.ParseInt(stamp, 10, 64)
	return before, err == nil && before > 0 && before <= time.Now().Unix() && stamp == strconv.FormatInt(before, 10)
}

func IsEHRegistrationPrepared(identity string) bool {
	_, ok := ehRegistrationStamp(identity, true)
	return ok
}

func PrepareEHRegistration(ctx context.Context, s *Service, scopeID, gid, identity string) (string, error) {
	return (ehInspection{ctx: ctx}).prepare(s, scopeID, gid, identity)
}

func (v ehInspection) prepare(s *Service, scopeID, gid, identity string) (string, error) {
	before, ok := ehRegistrationStamp(identity, false)
	if !ok || !ehGID.MatchString(gid) {
		return "", ErrEHOriginalChanged
	}
	v.before, v.contents = before, true
	matches, err := v.preview(s, scopeID, []string{gid})
	if err != nil {
		return "", err
	}
	if len(matches) != 1 || matches[0].Kind != "register" || !strings.HasPrefix(matches[0].Identity, identity+".") {
		return "", ErrEHOriginalChanged
	}
	return matches[0].Identity, nil
}

// Verify all content that requires streaming before taking the writer.
// The short transaction reopens the files and checks the complete version
// manifest, including file IDs and change times, immediately before commit.
func verifyEHRegistration(ctx context.Context, s *Service, scope EHScope, batch string, item EHItem) error {
	if !IsEHRegistrationPrepared(item.Identity) {
		return ErrEHOriginalChanged
	}
	active := s.ehBatch.Load()
	if active == nil || *active != batch {
		return ErrEHScope
	}
	base := item.Identity[:strings.LastIndexByte(item.Identity, '.')]
	v := ehInspection{ctx: ctx, active: func() bool { return s.ehBatch.Load() == active }}
	current, err := v.prepare(s, scope.ID, item.GID, base)
	if err != nil {
		return err
	}
	if current != item.Identity {
		return ErrEHOriginalChanged
	}
	return nil
}

func ehOriginalMatches(ctx context.Context, path, expected string) bool {
	before, ok := ehRegistrationStamp(expected, true)
	if !ok {
		return false
	}
	current, _, problem := (ehInspection{ctx: ctx, before: before}).inspect(path)
	return problem == "" && current != "" && strings.HasPrefix(expected, current+".")
}
