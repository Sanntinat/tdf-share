package audit

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Formats an export can be written in.
const (
	FormatNDJSON = "ndjson"
	FormatCSV    = "csv"
	FormatCEF    = "cef"
)

// Encoder writes records one at a time, so an export can stream.
type Encoder interface {
	Encode(r Record) error
	// Close flushes anything buffered.
	Close() error
}

// ContentType returns the MIME type and file extension for format, or
// ok=false if the format is unknown.
func ContentType(format string) (mimeType, ext string, ok bool) {
	switch format {
	case FormatNDJSON:
		return "application/x-ndjson", "ndjson", true
	case FormatCSV:
		return "text/csv; charset=utf-8", "csv", true
	case FormatCEF:
		return "text/plain; charset=utf-8", "cef", true
	}
	return "", "", false
}

// NewEncoder returns an encoder for format writing to w.
func NewEncoder(format string, w io.Writer) (Encoder, error) {
	switch format {
	case FormatNDJSON:
		return &ndjsonEncoder{enc: json.NewEncoder(w)}, nil
	case FormatCSV:
		c := &csvEncoder{w: csv.NewWriter(w)}
		return c, c.w.Write(csvHeader)
	case FormatCEF:
		return &cefEncoder{w: w}, nil
	}
	return nil, fmt.Errorf("unknown export format %q", format)
}

type ndjsonEncoder struct{ enc *json.Encoder }

func (n *ndjsonEncoder) Encode(r Record) error { return n.enc.Encode(r) }
func (n *ndjsonEncoder) Close() error          { return nil }

var csvHeader = []string{"id", "time", "action", "outcome", "actor", "actor_id", "file_id", "file_name", "file_owner", "remote_ip", "details", "hash"}

type csvEncoder struct{ w *csv.Writer }

func (c *csvEncoder) Encode(r Record) error {
	return c.w.Write([]string{
		strconv.FormatInt(r.ID, 10),
		r.Time.UTC().Format(time.RFC3339Nano),
		string(r.Action), r.Outcome, csvSafe(r.Actor), r.ActorID,
		r.FileID, csvSafe(r.FileName), r.FileOwner, r.RemoteIP,
		csvSafe(detailString(r.Details)), r.Hash,
	})
}

func (c *csvEncoder) Close() error {
	c.w.Flush()
	return c.w.Error()
}

// csvSafe stops spreadsheets from running a file name like "=HYPERLINK(...)"
// as a formula when someone opens the export.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func detailString(d map[string]string) string {
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(d)) {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(k + "=" + d[k])
	}
	return b.String()
}

// cefEncoder writes ArcSight Common Event Format, which Wazuh, Splunk,
// QRadar, Sentinel and most other SIEMs read without a custom parser.
type cefEncoder struct{ w io.Writer }

// cefSeverity maps actions to CEF severity (0-10).
var cefSeverity = map[Action]int{
	ActionClassify: 1,
	ActionUpload:   3,
	ActionDownload: 3,
	ActionPolicy:   5,
	ActionDelete:   5,
	ActionDenied:   7,
	ActionExport:   4,
}

func (c *cefEncoder) Encode(r Record) error {
	ext := []string{
		"rt=" + strconv.FormatInt(r.Time.UnixMilli(), 10),
		"externalId=" + strconv.FormatInt(r.ID, 10),
		"act=" + cefValue(string(r.Action)),
		"outcome=" + cefValue(r.Outcome),
		"suser=" + cefValue(r.Actor),
	}
	if r.ActorID != "" {
		ext = append(ext, "suid="+cefValue(r.ActorID))
	}
	if r.RemoteIP != "" {
		ext = append(ext, "src="+cefValue(r.RemoteIP))
	}
	if r.FileID != "" {
		ext = append(ext, "fileId="+cefValue(r.FileID), "fname="+cefValue(r.FileName))
	}
	if r.Details["level"] != "" {
		ext = append(ext, "cs1Label=level", "cs1="+cefValue(r.Details["level"]))
	}
	if r.Details["departments"] != "" {
		ext = append(ext, "cs2Label=departments", "cs2="+cefValue(r.Details["departments"]))
	}
	ext = append(ext, "cs3Label=hash", "cs3="+r.Hash)
	_, err := fmt.Fprintf(c.w, "CEF:0|tdf-share|tdf-share|1|%s|%s|%d|%s\n",
		cefHeader(string(r.Action)), cefHeader(eventName(r)), cefSeverity[r.Action], strings.Join(ext, " "))
	return err
}

func (c *cefEncoder) Close() error { return nil }

func eventName(r Record) string {
	switch r.Action {
	case ActionClassify:
		return "File classified"
	case ActionUpload:
		return "File encrypted and stored"
	case ActionDownload:
		return "File decrypted"
	case ActionDenied:
		return "Access denied by policy"
	case ActionDelete:
		return "File deleted"
	case ActionPolicy:
		return "File policy changed"
	case ActionExport:
		return "Audit log exported"
	}
	return string(r.Action)
}

var (
	cefHeaderEscaper = strings.NewReplacer(`\`, `\\`, `|`, `\|`, "\n", " ", "\r", " ")
	cefValueEscaper  = strings.NewReplacer(`\`, `\\`, `=`, `\=`, "\n", `\n`, "\r", `\r`)
)

func cefHeader(s string) string { return cefHeaderEscaper.Replace(s) }
func cefValue(s string) string  { return cefValueEscaper.Replace(s) }
