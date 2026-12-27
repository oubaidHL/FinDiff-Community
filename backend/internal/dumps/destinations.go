// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/networkini/findiff/backend/internal/remote"
	"github.com/networkini/findiff/backend/internal/store"
)

// Destination is a saved place to copy dumps to, as the API shows it: secrets are never included,
// only which of them are set.
type Destination struct {
	store.DumpDestination
	Config     remote.Config   `json:"config"`
	SecretsSet map[string]bool `json:"secrets_set"`
}

type DestinationInput struct {
	Name     string
	Config   remote.Config
	KeepLast int
}

func (s *Service) loadConfig(d *store.DumpDestination) (remote.Config, error) {
	plain, err := s.box.Decrypt(d.ConfigEncrypted)
	if err != nil {
		return remote.Config{}, fmt.Errorf("destination %q: its settings cannot be decrypted (was the master key changed?)", d.Name)
	}
	var c remote.Config
	if err := json.Unmarshal([]byte(plain), &c); err != nil {
		return remote.Config{}, err
	}
	return c, nil
}

// StoredConfig decrypts a saved destination's settings (secrets included): server-side use only.
func (s *Service) StoredConfig(d *store.DumpDestination) (remote.Config, error) {
	return s.loadConfig(d)
}

func (s *Service) view(d store.DumpDestination) (Destination, error) {
	c, err := s.loadConfig(&d)
	if err != nil {
		// Still list it, so it can be fixed or deleted.
		return Destination{DumpDestination: d, Config: remote.Config{Kind: d.Kind}, SecretsSet: map[string]bool{}}, nil
	}
	red, set := c.Redacted()
	return Destination{DumpDestination: d, Config: red, SecretsSet: set}, nil
}

func (s *Service) ListDestinations(ctx context.Context) ([]Destination, error) {
	rows, err := s.store.ListDumpDestinations(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Destination, 0, len(rows))
	for _, r := range rows {
		v, _ := s.view(r)
		out = append(out, v)
	}
	return out, nil
}

func (s *Service) GetDestination(ctx context.Context, id string) (*Destination, error) {
	d, err := s.store.GetDumpDestination(ctx, id)
	if err != nil || d == nil {
		return nil, err
	}
	v, _ := s.view(*d)
	return &v, nil
}

// TestDestination proves a configuration works end to end (write, list, delete). For SFTP it
// also returns the host key fingerprint the server presented when none was pinned yet.
func (s *Service) TestDestination(ctx context.Context, c remote.Config) (hostKey string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	st, seen, err := remote.Open(ctx, c)
	if err != nil {
		return "", err
	}
	defer st.Close()
	if err := remote.Probe(ctx, st); err != nil {
		return "", err
	}
	return seen, nil
}

// SaveDestination validates, tests and stores a destination (id empty = create). A destination
// that cannot be written to is never saved: the first real dump must not be where that is found out.
// The returned note is set when an SFTP host key was pinned.
func (s *Service) SaveDestination(ctx context.Context, id string, in DestinationInput, actor string) (savedID, note string, err error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		return "", "", errors.New("give the destination a name of up to 80 characters")
	}
	if in.KeepLast < 0 || in.KeepLast > 1000 {
		return "", "", errors.New("keep_last must be between 0 and 1000")
	}
	cfg := in.Config
	var cur *store.DumpDestination
	if id != "" {
		if cur, err = s.store.GetDumpDestination(ctx, id); err != nil || cur == nil {
			return "", "", errors.New("destination not found")
		}
		if old, lerr := s.loadConfig(cur); lerr == nil {
			if old.Kind != cfg.Kind {
				return "", "", errors.New("the kind of a destination cannot change: create a new one")
			}
			cfg = cfg.MergeSecrets(old)
		}
	}
	if err := cfg.Validate(); err != nil {
		return "", "", err
	}
	seen, err := s.TestDestination(ctx, cfg)
	if err != nil {
		return "", "", fmt.Errorf("the connection test failed: %w", err)
	}
	if cfg.Kind == remote.KindSFTP && cfg.HostKey == "" && seen != "" {
		cfg.HostKey = seen
		note = "The server's host key " + seen + " was pinned. Later connections are refused if it changes."
	}
	raw, _ := json.Marshal(cfg)
	enc, err := s.box.Encrypt(string(raw))
	if err != nil {
		return "", "", err
	}
	row := store.DumpDestination{Name: in.Name, Kind: cfg.Kind, ConfigEncrypted: enc, KeepLast: in.KeepLast, CreatedBy: actor}
	if cur != nil {
		row.ID = cur.ID
		return cur.ID, note, s.store.UpdateDumpDestination(ctx, row)
	}
	id, err = s.store.CreateDumpDestination(ctx, row)
	return id, note, err
}

// DestinationInUse names a schedule that still sends to the destination, for the delete guard.
func (s *Service) DestinationInUse(ctx context.Context, id string) (string, error) {
	scheds, err := s.store.ListDumpSchedules(ctx)
	if err != nil {
		return "", err
	}
	for _, sc := range scheds {
		var o ExportOptions
		if json.Unmarshal([]byte(sc.OptionsJSON), &o) != nil {
			continue
		}
		for _, d := range o.Destinations {
			if d == id {
				return sc.Name, nil
			}
		}
	}
	return "", nil
}

func (s *Service) checkDestinations(ctx context.Context, ids []string) error {
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			return errors.New("a destination is listed twice")
		}
		seen[id] = true
		d, err := s.store.GetDumpDestination(ctx, id)
		if err != nil {
			return err
		}
		if d == nil {
			return fmt.Errorf("destination %s not found", id)
		}
	}
	return nil
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func slug(s string) string {
	s = strings.Trim(unsafeName.ReplaceAllString(s, "_"), "._")
	if s == "" {
		return "database"
	}
	return s
}

// remoteKey is where a dump lands: one folder per database, the time and whether it is anonymised in the name.
func remoteKey(dbName string, at time.Time, anonymized bool) string {
	n := slug(dbName)
	tag := ""
	if anonymized {
		tag = "-anonymised"
	}
	return fmt.Sprintf("%s/%s-%s%s.fdump", n, n, at.UTC().Format("20060102-150405"), tag)
}

// sendFile copies a stored dump to each destination. Every destination is tried even when one
// fails; the returned error lists the ones that did. The dump is sent decrypted (as a download
// would be) so it can be imported anywhere: protect the destination accordingly.
func (s *Service) sendFile(ctx context.Context, j *jobCtx, fileName, dbName string, at time.Time, anonymized bool, ids []string) error {
	var failed []string
	for _, id := range ids {
		d, err := s.store.GetDumpDestination(ctx, id)
		if err != nil || d == nil {
			failed = append(failed, id+": destination not found")
			continue
		}
		if err := s.sendOne(ctx, j, d, fileName, dbName, at, anonymized); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			j.logf("error", "sending to %q failed: %v", d.Name, err)
			_ = s.store.RecordDumpDestinationUse(context.Background(), d.ID, "error", err.Error())
			_ = s.store.InsertAppEvent(context.Background(), store.AppEvent{
				EventType: "DUMP_UPLOAD_FAILED", SourceModule: "dumps", Severity: "ERROR",
				Message:      fmt.Sprintf("Dump of %q could not be sent to %q: %v", dbName, d.Name, err),
				MetadataJSON: "{}",
			})
			failed = append(failed, d.Name)
			continue
		}
		_ = s.store.RecordDumpDestinationUse(context.Background(), d.ID, "ok", "")
	}
	if len(failed) > 0 {
		return fmt.Errorf("not sent to: %s", strings.Join(failed, ", "))
	}
	return nil
}

func (s *Service) sendOne(ctx context.Context, j *jobCtx, d *store.DumpDestination, fileName, dbName string, at time.Time, anonymized bool) error {
	cfg, err := s.loadConfig(d)
	if err != nil {
		return err
	}
	st, _, err := remote.Open(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()

	f, plain, err := s.openPlain(&store.DumpJob{FileName: fileName})
	if err != nil {
		return err
	}
	defer f.Close()
	key := remoteKey(dbName, at, anonymized)
	j.logf("info", "sending to %q (%s) as %s", d.Name, d.Kind, key)
	started := time.Now()
	if err := st.Put(ctx, key, plain, -1); err != nil {
		return err
	}
	j.logf("info", "sent to %q in %s", d.Name, time.Since(started).Round(time.Millisecond))
	s.remoteRetention(ctx, j, st, d, dbName)
	return nil
}

// remoteRetention keeps the newest KeepLast dumps of this database at the destination.
func (s *Service) remoteRetention(ctx context.Context, j *jobCtx, st remote.Store, d *store.DumpDestination, dbName string) {
	if d.KeepLast <= 0 {
		return
	}
	objs, err := st.List(ctx, slug(dbName)+"/")
	if err != nil {
		j.logf("warn", "retention at %q skipped: %v", d.Name, err)
		return
	}
	var dumps []remote.Object
	for _, o := range objs {
		if strings.HasSuffix(o.Key, ".fdump") {
			dumps = append(dumps, o)
		}
	}
	sort.Slice(dumps, func(a, b int) bool {
		if !dumps[a].ModTime.Equal(dumps[b].ModTime) {
			return dumps[a].ModTime.After(dumps[b].ModTime)
		}
		return dumps[a].Key > dumps[b].Key // the timestamp in the name breaks ties
	})
	removed := 0
	for i := d.KeepLast; i < len(dumps); i++ {
		if err := st.Delete(ctx, dumps[i].Key); err != nil {
			j.logf("warn", "retention at %q: could not delete %s: %v", d.Name, dumps[i].Key, err)
			continue
		}
		removed++
	}
	if removed > 0 {
		j.logf("info", "retention at %q: removed %d older dump(s), kept the newest %d", d.Name, removed, d.KeepLast)
	}
}

// StartSend copies a finished dump to one destination as its own job, so progress and failure are visible.
func (s *Service) StartSend(ctx context.Context, sourceJobID, destinationID, createdBy string) (string, error) {
	src, err := s.store.GetDumpJob(ctx, sourceJobID)
	if err != nil {
		return "", err
	}
	if src == nil || src.FileName == "" || src.Status != store.DumpSucceeded {
		return "", errors.New("this job has no dump file to send")
	}
	if err := s.checkDestinations(ctx, []string{destinationID}); err != nil {
		return "", err
	}
	opts, _ := json.Marshal(map[string]string{"destination_id": destinationID})
	jobID, err := s.store.CreateDumpJob(ctx, store.DumpJob{
		Kind: store.DumpKindSend, DatabaseID: src.DatabaseID, DatabaseName: src.DatabaseName, EngineType: src.EngineType,
		OptionsJSON: string(opts), SourceJobID: src.ID, CreatedBy: createdBy,
	})
	if err != nil {
		return "", err
	}
	anon := IsAnonymized(src.OptionsJSON)
	s.run(jobID, func(ctx context.Context, j *jobCtx) error {
		j.progress(1, 0, 0, "")
		if err := s.sendFile(ctx, j, src.FileName, src.DatabaseName, src.CreatedAt, anon, []string{destinationID}); err != nil {
			return err
		}
		j.progress(1, 1, src.RowsDone, "")
		return nil
	})
	return jobID, nil
}
