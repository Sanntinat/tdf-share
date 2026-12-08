package policy

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"testing"

	"github.com/opentdf/platform/protocol/go/policy"
	"github.com/opentdf/platform/protocol/go/policy/attributes"
	"github.com/opentdf/platform/protocol/go/policy/namespaces"
	"github.com/opentdf/platform/protocol/go/policy/subjectmapping"

	"github.com/Sanntinat/tdf-share/backend/internal/classify"
)

// fakeAPI is an in-memory policy service.
type fakeAPI struct {
	namespaces []*policy.Namespace
	attrs      []*policy.Attribute
	mappings   map[string][]*policy.Condition // by value ID
	calls      int
}

func (f *fakeAPI) ListNamespaces(context.Context, *namespaces.ListNamespacesRequest) (*namespaces.ListNamespacesResponse, error) {
	return &namespaces.ListNamespacesResponse{Namespaces: f.namespaces}, nil
}

func (f *fakeAPI) CreateNamespace(_ context.Context, r *namespaces.CreateNamespaceRequest) (*namespaces.CreateNamespaceResponse, error) {
	f.calls++
	ns := &policy.Namespace{Id: fmt.Sprintf("ns-%d", len(f.namespaces)), Name: r.GetName()}
	f.namespaces = append(f.namespaces, ns)
	return &namespaces.CreateNamespaceResponse{Namespace: ns}, nil
}

func (f *fakeAPI) ListAttributes(context.Context, *attributes.ListAttributesRequest) (*attributes.ListAttributesResponse, error) {
	return &attributes.ListAttributesResponse{Attributes: f.attrs}, nil
}

func (f *fakeAPI) CreateAttribute(_ context.Context, r *attributes.CreateAttributeRequest) (*attributes.CreateAttributeResponse, error) {
	f.calls++
	a := &policy.Attribute{Id: "attr-" + r.GetName(), Name: r.GetName(), Rule: r.GetRule()}
	for _, v := range r.GetValues() {
		a.Values = append(a.Values, &policy.Value{Id: r.GetName() + "/" + v, Value: v, Fqn: v})
	}
	f.attrs = append(f.attrs, a)
	return &attributes.CreateAttributeResponse{Attribute: a}, nil
}

func (f *fakeAPI) CreateAttributeValue(_ context.Context, r *attributes.CreateAttributeValueRequest) (*attributes.CreateAttributeValueResponse, error) {
	f.calls++
	for _, a := range f.attrs {
		if a.GetId() == r.GetAttributeId() {
			v := &policy.Value{Id: a.GetName() + "/" + r.GetValue(), Value: r.GetValue()}
			a.Values = append(a.Values, v)
			return &attributes.CreateAttributeValueResponse{Value: v}, nil
		}
	}
	return nil, fmt.Errorf("no attribute %s", r.GetAttributeId())
}

func (f *fakeAPI) CreateSubjectMapping(_ context.Context, r *subjectmapping.CreateSubjectMappingRequest) (*subjectmapping.CreateSubjectMappingResponse, error) {
	f.calls++
	if f.mappings == nil {
		f.mappings = map[string][]*policy.Condition{}
	}
	cond := r.GetNewSubjectConditionSet().GetSubjectSets()[0].GetConditionGroups()[0].GetConditions()[0]
	f.mappings[r.GetAttributeValueId()] = append(f.mappings[r.GetAttributeValueId()], cond)
	return &subjectmapping.CreateSubjectMappingResponse{}, nil
}

// ListSubjectMappings pages one mapping at a time to exercise pagination.
func (f *fakeAPI) ListSubjectMappings(_ context.Context, r *subjectmapping.ListSubjectMappingsRequest) (*subjectmapping.ListSubjectMappingsResponse, error) {
	ids := make([]string, 0, len(f.mappings))
	for id := range f.mappings {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	off := int(r.GetPagination().GetOffset())
	resp := &subjectmapping.ListSubjectMappingsResponse{Pagination: &policy.PageResponse{}}
	if off < len(ids) {
		resp.SubjectMappings = []*policy.SubjectMapping{{AttributeValue: &policy.Value{Id: ids[off]}}}
		if off+1 < len(ids) {
			resp.Pagination.NextOffset = int32(off + 1) //nolint:gosec // tiny test data
		}
	}
	return resp, nil
}

func TestBootstrapCreatesAndIsIdempotent(t *testing.T) {
	t.Parallel()
	api := &fakeAPI{}
	s := Scheme{Namespace: "tdf-share.local", Departments: []string{"legal", "hr"}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	if err := Bootstrap(t.Context(), api, s, log); err != nil {
		t.Fatal(err)
	}
	if len(api.namespaces) != 1 || len(api.attrs) != 2 {
		t.Fatalf("namespaces=%v attrs=%v", api.namespaces, api.attrs)
	}
	var order []string
	for _, v := range api.attrs[0].GetValues() {
		order = append(order, v.GetValue())
	}
	if !slices.Equal(order, []string{"restricted", "confidential", "internal", "public"}) {
		t.Errorf("hierarchy order = %v", order)
	}

	check := func(valueID, selector, want string) {
		t.Helper()
		conds := api.mappings[valueID]
		if len(conds) != 1 || conds[0].GetSubjectExternalSelectorValue() != selector || !slices.Equal(conds[0].GetSubjectExternalValues(), []string{want}) {
			t.Errorf("%s mapping = %v", valueID, conds)
		}
	}
	check("classification/internal", ".realm_access.roles[]", StandardRole)
	check("classification/confidential", ".groups[]", ClearanceGroup(classify.Confidential))
	check("classification/restricted", ".groups[]", "clearance-restricted")
	check("department/legal", ".groups[]", "legal")
	check("department/hr", ".groups[]", "hr")
	if _, ok := api.mappings["classification/public"]; ok {
		t.Error("public should be covered by the hierarchy, not mapped")
	}

	before := api.calls
	if err := Bootstrap(t.Context(), api, s, log); err != nil {
		t.Fatal(err)
	}
	if api.calls != before {
		t.Errorf("second run made %d changes, want 0", api.calls-before)
	}

	// A new department is added to the existing attribute.
	s.Departments = append(s.Departments, "finance")
	if err := Bootstrap(t.Context(), api, s, log); err != nil {
		t.Fatal(err)
	}
	check("department/finance", ".groups[]", "finance")
}

func TestBootstrapRefusesWrongRule(t *testing.T) {
	t.Parallel()
	api := &fakeAPI{
		namespaces: []*policy.Namespace{{Id: "ns", Name: "x.local"}},
		attrs:      []*policy.Attribute{{Id: "a", Name: ClassificationAttr, Rule: policy.AttributeRuleTypeEnum_ATTRIBUTE_RULE_TYPE_ENUM_ALL_OF}},
	}
	err := Bootstrap(t.Context(), api, Scheme{Namespace: "x.local"}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil {
		t.Fatal("expected an error for an attribute with the wrong rule")
	}
}

func TestSchemeFQNs(t *testing.T) {
	t.Parallel()
	s := Scheme{Namespace: "tdf-share.local", Departments: DefaultDepartments}
	got := s.FQNs(classify.Confidential, []string{"legal"})
	want := []string{
		"https://tdf-share.local/attr/classification/value/confidential",
		"https://tdf-share.local/attr/department/value/legal",
	}
	if !slices.Equal(got, want) {
		t.Errorf("FQNs = %v", got)
	}
	if _, err := s.NormalizeDepartments([]string{"legal", "sales"}); err == nil {
		t.Error("unknown department accepted")
	}
	norm, err := s.NormalizeDepartments([]string{" HR", "legal", "hr", ""})
	if err != nil || !slices.Equal(norm, []string{"hr", "legal"}) {
		t.Errorf("NormalizeDepartments = %v, %v", norm, err)
	}
}
