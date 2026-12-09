// Package policy describes the attributes tdf-share puts on every file and
// creates them in the OpenTDF platform.
//
// Two attributes make up a file's policy:
//
//   - classification, a hierarchy: restricted > confidential > internal >
//     public. People entitled to a level can open files at that level and
//     below.
//   - department, any of: a file shared with legal and finance can be opened
//     by anyone in either department. A file with no department is open to
//     everyone with enough clearance.
package policy

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Sanntinat/tdf-share/backend/internal/classify"
)

// Attribute names inside the namespace.
const (
	ClassificationAttr = "classification"
	DepartmentAttr     = "department"
)

// DefaultDepartments are created when DEPARTMENTS is not set.
var DefaultDepartments = []string{"legal", "hr", "engineering", "finance"}

// Scheme is the attribute layout of one tdf-share installation.
type Scheme struct {
	// Namespace is the OpenTDF namespace, a host name such as tdf-share.local.
	Namespace string
	// Departments are the values of the department attribute.
	Departments []string
}

// Levels returns the classification levels from highest to lowest, the order
// OpenTDF uses for a hierarchy attribute.
func Levels() []classify.Level {
	return []classify.Level{classify.Restricted, classify.Confidential, classify.Internal, classify.Public}
}

// ClassificationFQN returns the attribute value FQN for a level.
func (s Scheme) ClassificationFQN(l classify.Level) string {
	return s.valueFQN(ClassificationAttr, l.String())
}

// DepartmentFQN returns the attribute value FQN for a department.
func (s Scheme) DepartmentFQN(d string) string {
	return s.valueFQN(DepartmentAttr, d)
}

// FQNs returns the attribute values for a file with the given level that is
// shared with departments.
func (s Scheme) FQNs(level classify.Level, departments []string) []string {
	out := make([]string, 0, 1+len(departments))
	out = append(out, s.ClassificationFQN(level))
	for _, d := range departments {
		out = append(out, s.DepartmentFQN(d))
	}
	return out
}

// NormalizeDepartments lower-cases, sorts and de-duplicates departments and
// rejects the ones the scheme doesn't know.
func (s Scheme) NormalizeDepartments(in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	for _, d := range in {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" {
			continue
		}
		if !slices.Contains(s.Departments, d) {
			return nil, fmt.Errorf("unknown department %q", d)
		}
		out = append(out, d)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func (s Scheme) valueFQN(attr, value string) string {
	return fmt.Sprintf("https://%s/attr/%s/value/%s", s.Namespace, attr, value)
}

// ClearanceGroup is the identity provider group that grants a
// classification level. Internal (and so public) is granted to every user
// with the opentdf-standard role instead, see Bootstrap.
func ClearanceGroup(l classify.Level) string {
	return "clearance-" + l.String()
}
