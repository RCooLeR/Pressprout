package extension

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/RCooLeR/Pressprout/pkg/extension/publicview"
	"github.com/google/uuid"
	"golang.org/x/text/language"
)

const (
	ModulePublicAggregate       = "module.public-aggregate"
	MaxPublicAggregateViewBytes = 16 << 10
	MaxPublicAggregateRows      = 100
)

var ErrPublicAggregateTooLarge = errors.New("public aggregate view exceeds its size limit")
var ErrPublicAggregateUnavailable = errors.New("public aggregate view unavailable")
var publicAttributePattern = regexp.MustCompile("^[a-z][a-z0-9_]{0,63}$")

// PublicAggregateTarget selects one UUID attribute and an aggregate owned by
// this same compiled module. It never names SQL or a private record version.
type PublicAggregateTarget struct {
	Aggregate string `json:"aggregate"`
	Attribute string `json:"attribute"`
}

// PublicAggregateInput contains only an approved public projection and native
// article locale. It carries no private state, record version or host handle.
type PublicAggregateInput struct {
	RecordID   uuid.UUID
	Locale     string
	PublicData json.RawMessage
}
type PublicMoney = publicview.Money
type PublicAggregateRow = publicview.Row
type PublicAggregateView = publicview.View

type PublicAggregatePresenter func(context.Context, PublicAggregateInput) (PublicAggregateView, error)
type PublicAggregateBinding struct {
	Owner     string
	Spec      BlockSpec
	Aggregate AggregateBinding
}

func cloneBlock(spec BlockSpec) BlockSpec {
	if spec.PublicAggregate != nil {
		target := *spec.PublicAggregate
		spec.PublicAggregate = &target
	}
	return spec
}
func validatePublicAggregateTarget(m Manifest, spec BlockSpec, capabilities map[string]bool) error {
	target := spec.PublicAggregate
	if target == nil {
		return nil
	}
	if spec.TargetType != "" || !capabilities[ModulePublicAggregate] || !capabilities[ModuleStorage] || !publicAttributePattern.MatchString(target.Attribute) {
		return errors.New("public aggregate block requires an owned target and its capability")
	}
	minimum, valid := CompareVersions(strings.TrimPrefix(m.ExtensionAPI, "^"), "1.2.0")
	if !valid || minimum < 0 {
		return errors.New("public aggregate blocks require extension API 1.2.0 or newer")
	}
	for _, aggregate := range m.Aggregates {
		if aggregate.ID == target.Aggregate {
			return nil
		}
	}
	return errors.New("public aggregate block must reference an aggregate declared by its own module")
}
func (r *Registry) PublicAggregateBlock(id string, version int) (PublicAggregateBinding, bool) {
	if r == nil {
		return PublicAggregateBinding{}, false
	}
	owner, spec, ok := r.Block(id, version)
	if !ok || spec.PublicAggregate == nil {
		return PublicAggregateBinding{}, false
	}
	aggregate, ok := r.Aggregate(spec.PublicAggregate.Aggregate)
	if !ok || aggregate.Owner != owner {
		return PublicAggregateBinding{}, false
	}
	return PublicAggregateBinding{Owner: owner, Spec: spec, Aggregate: aggregate}, true
}

// PresentPublicAggregate uses the same admission pool as other registry hooks.
// The host gives all presenters on a page one shared deadline.
func (r *Registry) PresentPublicAggregate(ctx context.Context, id string, version int, input PublicAggregateInput) (PublicAggregateView, error) {
	var empty PublicAggregateView
	_, ok := r.PublicAggregateBlock(id, version)
	if !ok || input.RecordID == uuid.Nil || len(input.Locale) > 64 || !validPublicLocale(input.Locale) {
		return empty, ErrPublicAggregateUnavailable
	}
	raw, err := CanonicalManagementObject(input.PublicData, MaxAggregatePublicBytes)
	if err != nil {
		return empty, ErrPublicAggregateUnavailable
	}
	input.PublicData = bytes.Clone(raw)
	run := r.blocks[id].present
	return runBoundedHook(ctx, r.slots, ErrPublicAggregateUnavailable, func(ctx context.Context) (PublicAggregateView, error) {
		view, err := run(ctx, input)
		if err != nil || !validPublicAggregateView(view) {
			return empty, ErrPublicAggregateUnavailable
		}
		// Never retain slices or pointers owned by the trusted callback.
		view.Rows = append([]PublicAggregateRow{}, view.Rows...)
		for index := range view.Rows {
			if view.Rows[index].Money != nil {
				money := *view.Rows[index].Money
				view.Rows[index].Money = &money
			}
		}
		return view, nil
	})
}
func validPublicLocale(locale string) bool {
	if len(locale) < 1 || len(locale) > 35 {
		return false
	}
	tag, err := language.Parse(locale)
	return err == nil && tag.String() == locale
}
func canonicalPublicInteger(text string, positive bool) bool {
	if len(text) < 1 || len(text) > 19 || len(text) > 1 && text[0] == '0' || positive && text == "0" {
		return false
	}
	for _, character := range text {
		if character < '0' || character > '9' {
			return false
		}
	}
	_, err := strconv.ParseInt(text, 10, 64)
	return err == nil
}
func validPublicAggregateView(view PublicAggregateView) bool {
	if !canonicalPublicInteger(view.ApprovedRevision, true) || !canonicalPublicInteger(view.SourceAggregateVersion, true) || len(view.Rows) > MaxPublicAggregateRows ||
		len(view.Text) > MaxBlockTextBytes || view.Text != "" && !validBlockText(view.Text) || view.Text == "" && len(view.Rows) == 0 {
		return false
	}
	seen := map[uuid.UUID]bool{}
	for _, row := range view.Rows {
		if row.ID == uuid.Nil || seen[row.ID] || !validBlockText(row.Text) {
			return false
		}
		seen[row.ID] = true
		if money := row.Money; money != nil {
			if !canonicalPublicInteger(money.AmountMinor, false) || len(money.Currency) != 3 || money.Exponent < 0 || money.Exponent > 4 {
				return false
			}
			for _, character := range money.Currency {
				if character < 'A' || character > 'Z' {
					return false
				}
			}
		}
	}
	raw, err := json.Marshal(view)
	return err == nil && len(raw) <= MaxPublicAggregateViewBytes
}
