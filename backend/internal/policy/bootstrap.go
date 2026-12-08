package policy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/opentdf/platform/protocol/go/policy"
	"github.com/opentdf/platform/protocol/go/policy/attributes"
	"github.com/opentdf/platform/protocol/go/policy/namespaces"
	"github.com/opentdf/platform/protocol/go/policy/subjectmapping"

	"github.com/Sanntinat/tdf-share/backend/internal/classify"
)

// API is the part of the OpenTDF policy service Bootstrap uses. The SDK's
// clients satisfy it; tests use a fake.
type API interface {
	ListNamespaces(ctx context.Context, req *namespaces.ListNamespacesRequest) (*namespaces.ListNamespacesResponse, error)
	CreateNamespace(ctx context.Context, req *namespaces.CreateNamespaceRequest) (*namespaces.CreateNamespaceResponse, error)
	ListAttributes(ctx context.Context, req *attributes.ListAttributesRequest) (*attributes.ListAttributesResponse, error)
	CreateAttribute(ctx context.Context, req *attributes.CreateAttributeRequest) (*attributes.CreateAttributeResponse, error)
	CreateAttributeValue(ctx context.Context, req *attributes.CreateAttributeValueRequest) (*attributes.CreateAttributeValueResponse, error)
	ListSubjectMappings(ctx context.Context, req *subjectmapping.ListSubjectMappingsRequest) (*subjectmapping.ListSubjectMappingsResponse, error)
	CreateSubjectMapping(ctx context.Context, req *subjectmapping.CreateSubjectMappingRequest) (*subjectmapping.CreateSubjectMappingResponse, error)
}

// StandardRole is the realm role every tdf-share user has. It grants the
// internal level.
const StandardRole = "opentdf-standard"

// Bootstrap creates the namespace, both attributes and their subject
// mappings. It only adds what is missing, so it is safe to run on every
// start, and it never touches a value that already has subject mappings:
// an administrator may have changed them on purpose.
func Bootstrap(ctx context.Context, api API, s Scheme, log *slog.Logger) error {
	if s.Namespace == "" {
		return errors.New("namespace is empty")
	}
	if err := ensureNamespace(ctx, api, s.Namespace, log); err != nil {
		return err
	}

	levels := make([]string, 0, len(Levels()))
	for _, l := range Levels() {
		levels = append(levels, l.String())
	}
	attrs, err := existingAttributes(ctx, api, s.Namespace)
	if err != nil {
		return err
	}
	nsID, err := namespaceID(ctx, api, s.Namespace)
	if err != nil {
		return err
	}

	classification, err := ensureAttribute(ctx, api, attrs, nsID, ClassificationAttr,
		policy.AttributeRuleTypeEnum_ATTRIBUTE_RULE_TYPE_ENUM_HIERARCHY, levels, log)
	if err != nil {
		return err
	}
	department, err := ensureAttribute(ctx, api, attrs, nsID, DepartmentAttr,
		policy.AttributeRuleTypeEnum_ATTRIBUTE_RULE_TYPE_ENUM_ANY_OF, s.Departments, log)
	if err != nil {
		return err
	}

	mapped, err := mappedValues(ctx, api)
	if err != nil {
		return err
	}
	for _, l := range Levels() {
		v := classification[l.String()]
		var cond *policy.Condition
		switch l {
		case classify.Public:
			continue // covered by internal: the hierarchy grants lower levels
		case classify.Internal:
			cond = in(".realm_access.roles[]", StandardRole)
		default:
			cond = in(".groups[]", ClearanceGroup(l))
		}
		if err := ensureMapping(ctx, api, mapped, v, cond, log); err != nil {
			return err
		}
	}
	for _, d := range s.Departments {
		if err := ensureMapping(ctx, api, mapped, department[d], in(".groups[]", d), log); err != nil {
			return err
		}
	}
	return nil
}

func ensureNamespace(ctx context.Context, api API, name string, log *slog.Logger) error {
	if _, err := namespaceID(ctx, api, name); err == nil {
		return nil
	}
	if _, err := api.CreateNamespace(ctx, &namespaces.CreateNamespaceRequest{Name: name}); err != nil {
		return fmt.Errorf("create namespace %s: %w", name, err)
	}
	log.InfoContext(ctx, "created namespace", slog.String("namespace", name))
	return nil
}

var errNoNamespace = errors.New("namespace not found")

func namespaceID(ctx context.Context, api API, name string) (string, error) {
	resp, err := api.ListNamespaces(ctx, &namespaces.ListNamespacesRequest{})
	if err != nil {
		return "", fmt.Errorf("list namespaces: %w", err)
	}
	for _, ns := range resp.GetNamespaces() {
		if ns.GetName() == name {
			return ns.GetId(), nil
		}
	}
	return "", errNoNamespace
}

func existingAttributes(ctx context.Context, api API, ns string) (map[string]*policy.Attribute, error) {
	resp, err := api.ListAttributes(ctx, &attributes.ListAttributesRequest{Namespace: ns})
	if err != nil {
		return nil, fmt.Errorf("list attributes: %w", err)
	}
	out := make(map[string]*policy.Attribute, len(resp.GetAttributes()))
	for _, a := range resp.GetAttributes() {
		out[a.GetName()] = a
	}
	return out, nil
}

// ensureAttribute returns the attribute's values by name, creating the
// attribute or the missing values first.
func ensureAttribute(
	ctx context.Context, api API, existing map[string]*policy.Attribute, nsID, name string,
	rule policy.AttributeRuleTypeEnum, values []string, log *slog.Logger,
) (map[string]*policy.Value, error) {
	attr, ok := existing[name]
	if !ok {
		resp, err := api.CreateAttribute(ctx, &attributes.CreateAttributeRequest{
			NamespaceId: nsID,
			Name:        name,
			Rule:        rule,
			Values:      values,
		})
		if err != nil {
			return nil, fmt.Errorf("create attribute %s: %w", name, err)
		}
		log.InfoContext(ctx, "created attribute", slog.String("attribute", name), slog.Any("values", values))
		attr = resp.GetAttribute()
	} else if attr.GetRule() != rule {
		return nil, fmt.Errorf("attribute %s exists with rule %s, expected %s", name, attr.GetRule(), rule)
	}

	byName := make(map[string]*policy.Value, len(values))
	for _, v := range attr.GetValues() {
		byName[v.GetValue()] = v
	}
	for _, want := range values {
		if _, ok := byName[want]; ok {
			continue
		}
		if rule == policy.AttributeRuleTypeEnum_ATTRIBUTE_RULE_TYPE_ENUM_HIERARCHY {
			// New values go to the bottom of a hierarchy, which would put
			// them in the wrong place. Better to stop and say so.
			return nil, fmt.Errorf("attribute %s is missing value %q; fix it by hand, a new value would land at the wrong level", name, want)
		}
		resp, err := api.CreateAttributeValue(ctx, &attributes.CreateAttributeValueRequest{AttributeId: attr.GetId(), Value: want})
		if err != nil {
			return nil, fmt.Errorf("add %s to attribute %s: %w", want, name, err)
		}
		log.InfoContext(ctx, "added attribute value", slog.String("attribute", name), slog.String("value", want))
		byName[want] = resp.GetValue()
	}
	return byName, nil
}

// mappedValues returns the IDs of the attribute values that already have
// at least one subject mapping. It lists every mapping: the namespace
// filter of this call is not honored by every platform version.
func mappedValues(ctx context.Context, api API) (map[string]bool, error) {
	out := map[string]bool{}
	var offset int32
	for {
		resp, err := api.ListSubjectMappings(ctx, &subjectmapping.ListSubjectMappingsRequest{
			Pagination: &policy.PageRequest{Offset: offset},
		})
		if err != nil {
			return nil, fmt.Errorf("list subject mappings: %w", err)
		}
		for _, sm := range resp.GetSubjectMappings() {
			out[sm.GetAttributeValue().GetId()] = true
		}
		next := resp.GetPagination().GetNextOffset()
		if next <= offset || len(resp.GetSubjectMappings()) == 0 {
			return out, nil
		}
		offset = next
	}
}

func ensureMapping(ctx context.Context, api API, mapped map[string]bool, v *policy.Value, cond *policy.Condition, log *slog.Logger) error {
	if v == nil {
		return errors.New("attribute value missing after creation")
	}
	if mapped[v.GetId()] {
		return nil
	}
	_, err := api.CreateSubjectMapping(ctx, &subjectmapping.CreateSubjectMappingRequest{
		AttributeValueId: v.GetId(),
		Actions:          []*policy.Action{{Name: "read"}},
		NewSubjectConditionSet: &subjectmapping.SubjectConditionSetCreate{
			SubjectSets: []*policy.SubjectSet{{
				ConditionGroups: []*policy.ConditionGroup{{
					BooleanOperator: policy.ConditionBooleanTypeEnum_CONDITION_BOOLEAN_TYPE_ENUM_OR,
					Conditions:      []*policy.Condition{cond},
				}},
			}},
		},
	})
	if err != nil {
		return fmt.Errorf("map subjects to %s: %w", v.GetFqn(), err)
	}
	log.InfoContext(ctx, "created subject mapping",
		slog.String("value", v.GetFqn()),
		slog.String("selector", cond.GetSubjectExternalSelectorValue()),
		slog.Any("in", cond.GetSubjectExternalValues()))
	return nil
}

func in(selector string, values ...string) *policy.Condition {
	return &policy.Condition{
		SubjectExternalSelectorValue: selector,
		Operator:                     policy.SubjectMappingOperatorEnum_SUBJECT_MAPPING_OPERATOR_ENUM_IN,
		SubjectExternalValues:        values,
	}
}
