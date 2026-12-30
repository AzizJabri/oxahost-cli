// Package backup keeps copies of DNS zones in files.
package backup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/AzizJabri/oxahost-cli/internal/model"
	"github.com/AzizJabri/oxahost-cli/internal/session"
)

const (
	version = 1
	keep    = 50 // automatic backups per domain
)

// File is a backup of one zone.
type File struct {
	Version   int       `json:"version"`
	Domain    string    `json:"domain"`
	CreatedAt time.Time `json:"created_at"`
	Records   []Record  `json:"records"`
}

// Record is a record without its id, which is only a position in the zone.
type Record struct {
	Name     string  `json:"name"`
	Type     string  `json:"type"`
	Content  string  `json:"content"`
	TTL      *int    `json:"ttl"`
	Priority *int    `json:"priority"`
	Comment  *string `json:"comment"`
}

// FromModel drops what does not belong in a backup.
func FromModel(r model.Record) Record {
	return Record{r.Name, r.Type, r.ContentString(), r.TTL, r.Priority, r.Comment}
}

// New makes a backup of a zone's records.
func New(domain string, recs []model.Record) (*File, error) {
	f := &File{Version: version, Domain: model.NormalizeDomain(domain), CreatedAt: time.Now().UTC().Truncate(time.Millisecond)}
	for _, r := range recs {
		f.Records = append(f.Records, FromModel(r))
	}
	// Every zone has one; without it the page was not read properly.
	if !slices.ContainsFunc(f.Records, func(r Record) bool { return r.Type == "SOA" }) {
		return nil, errors.New("The list of records looks incomplete (it has no SOA record)")
	}
	return f, nil
}

// Models returns the records as the rest of the program uses them.
func (f *File) Models() []model.Record {
	recs := make([]model.Record, len(f.Records))
	for i, r := range f.Records {
		recs[i] = model.Record{Name: r.Name, Type: r.Type, Content: r.Content, TTL: r.TTL, Priority: r.Priority, Comment: r.Comment}
	}
	return recs
}

// JSON is the content of the file.
func (f *File) JSON() ([]byte, error) {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(f)
	return []byte(b.String()), err
}

// Create writes the backup to a new file; it never replaces one.
func (f *File) Create(path string) error {
	data, err := f.JSON()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = out.Write(data)
	return errors.Join(err, out.Close())
}

// Load reads a backup of domain. ref is a path or the name of an automatic backup.
func Load(domain, ref string) (*File, error) {
	path := ref
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) && filepath.Base(ref) == ref {
		if dir, err := autoDir(domain); err == nil {
			path = filepath.Join(dir, strings.TrimSuffix(ref, ".json")+".json")
		}
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("There is no backup '%s'; `oxahost dns restore %s` lists the automatic ones", ref, domain)
	} else if err != nil {
		return nil, err
	}
	f, err := parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s is not a usable backup: %w", ref, err)
	}
	if f.Domain != model.NormalizeDomain(domain) {
		return nil, fmt.Errorf("%s is a backup of %s, not of %s", ref, f.Domain, domain)
	}
	return f, nil
}

func parse(data []byte) (*File, error) {
	var f File
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, err
	}
	switch {
	case f.Version == 0 || f.Domain == "":
		return nil, errors.New("not made by `oxahost dns backup`")
	case f.Version > version:
		return nil, errors.New("made by a newer version of oxahost")
	case !slices.ContainsFunc(f.Records, func(r Record) bool { return r.Type == "SOA" }):
		return nil, errors.New("incomplete, as it has no SOA record")
	}
	f.Domain = model.NormalizeDomain(f.Domain)
	for i, r := range f.Records {
		if r.Name == "" || r.Type == "" || strings.TrimSpace(r.Content) == "" || r.Type != strings.ToUpper(r.Type) {
			return nil, fmt.Errorf("record %d has no valid name, type or content", i+1)
		}
	}
	return &f, nil
}

// ------------------------------------------------------- automatic backups

// Auto is an automatic backup.
type Auto struct {
	Name string // accepted by Load
	Path string
	*File
}

var (
	reDomain = regexp.MustCompile(`^[a-z0-9_-]+(\.[a-z0-9_-]+)*$`)
	reAuto   = regexp.MustCompile(`^\d{8}T\d{6}\.\d{3}Z\.json$`)
)

func autoDir(domain string) (string, error) {
	domain = model.NormalizeDomain(domain)
	if !reDomain.MatchString(domain) {
		return "", fmt.Errorf("'%s' is not a domain name", domain)
	}
	return filepath.Join(session.ConfigDir(), "backups", domain), nil
}

// SaveAuto stores a copy of a zone that is about to change and returns its name.
// Only the last copies are kept. A zone equal to the last copy is not stored again.
func SaveAuto(domain string, recs []model.Record) (string, error) {
	f, err := New(domain, recs)
	if err != nil {
		return "", err
	}
	dir, err := autoDir(domain)
	if err != nil {
		return "", err
	}
	if old, _ := autoFiles(dir); len(old) > 0 {
		data, err := os.ReadFile(filepath.Join(dir, old[0]))
		if last, perr := parse(data); err == nil && perr == nil && reflect.DeepEqual(last.Records, f.Records) {
			return strings.TrimSuffix(old[0], ".json"), nil
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := ""
	for { // two programs may do this at the same moment
		name = f.CreatedAt.Format("20060102T150405.000Z")
		if err = f.Create(filepath.Join(dir, name+".json")); !errors.Is(err, fs.ErrExist) {
			break
		}
		f.CreatedAt = f.CreatedAt.Add(time.Millisecond)
	}
	if err != nil {
		return "", err
	}
	if files, err := autoFiles(dir); err == nil && len(files) > keep {
		for _, old := range files[keep:] {
			os.Remove(filepath.Join(dir, old))
		}
	}
	return name, nil
}

// autoFiles lists the automatic backups in dir, newest first.
func autoFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var names []string
	for _, e := range entries {
		if reAuto.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	slices.Reverse(names)
	return names, err
}

// ListAuto returns the automatic backups of domain, newest first.
func ListAuto(domain string) ([]Auto, error) {
	dir, err := autoDir(domain)
	if err != nil {
		return nil, err
	}
	names, err := autoFiles(dir)
	if err != nil {
		return nil, err
	}
	var out []Auto
	for _, name := range names {
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if f, err := parse(data); err == nil {
			out = append(out, Auto{strings.TrimSuffix(name, ".json"), path, f})
		}
	}
	return out, nil
}
