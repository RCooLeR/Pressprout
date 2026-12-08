package app

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/modules/resourcetools"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
	publicaggregate "github.com/RCooLeR/Pressprout/pkg/extension/testdata/public-aggregate"
)

const aggregateFixtureOwner = "example.public-view"
const aggregateFixtureRecords = aggregateFixtureOwner + ".records"
const aggregateFixtureBlock = "example.offer"

var aggregateFixtureSite = uuid.MustParse("019ab080-cccc-7000-8000-000000000101")
var aggregateFixtureHost = uuid.MustParse("019ab080-cccc-7000-8000-000000000102")
var aggregateFixtureProduct = uuid.MustParse("019ab080-cccc-7000-8000-000000000103")

type aggregateFixtureOffer struct {
	Published bool                          `json:"published"`
	View      extension.PublicAggregateView `json:"view"`
}
type aggregateFixturePayload struct {
	Public json.RawMessage `json:"public,omitempty"`
	Marker string          `json:"marker,omitempty"`
}
type aggregateFixturePause struct {
	entered, release chan struct{}
	once             sync.Once
}
type aggregateFixtureControl struct {
	calls atomic.Int32
	pause atomic.Pointer[aggregateFixturePause]
}

func aggregateFixtureRegistry(t *testing.T, control *aggregateFixtureControl) *extension.Registry {
	t.Helper()
	builder := extension.NewBuilder()
	if err := resourcetools.Register(builder); err != nil {
		t.Fatal(err)
	}
	handlers := extension.Handlers{
		Management: map[string]extension.ManagementCommand{
			aggregateFixtureOwner + ".save": func(_ context.Context, input extension.ManagementInput) (extension.AggregateChange, error) {
				var payload aggregateFixturePayload
				if err := extension.DecodeManagementData(input.Payload, &payload); err != nil {
					return extension.AggregateChange{}, err
				}
				public := input.Current.PublicData
				if len(payload.Public) > 0 {
					public = payload.Public
					var offer aggregateFixtureOffer
					if extension.DecodeManagementData(public, &offer) == nil && offer.Published {
						if input.Current.Version < 1 {
							return extension.AggregateChange{}, errors.New("save a private draft first")
						}
						offer.View.SourceAggregateVersion = strconv.FormatInt(input.Current.Version, 10)
						public, _ = json.Marshal(offer)
					}
				}
				if len(public) == 0 {
					public = json.RawMessage("{}")
				}
				private, _ := json.Marshal(map[string]string{"private_supplier_cost_minor": "991337", "marker": payload.Marker})
				return extension.AggregateChange{PrivateData: private, PublicData: public}, nil
			},
			aggregateFixtureOwner + ".purge": func(context.Context, extension.ManagementInput) (extension.AggregateChange, error) {
				return extension.AggregateChange{Purge: true}, nil
			},
		},
		Aggregates: map[string]extension.AggregateValidator{aggregateFixtureRecords: func(context.Context, extension.AggregateSnapshot) error { return nil }},
		PublicAggregates: map[string]extension.PublicAggregatePresenter{aggregateFixtureBlock: func(ctx context.Context, input extension.PublicAggregateInput) (extension.PublicAggregateView, error) {
			control.calls.Add(1)
			if pause := control.pause.Load(); pause != nil {
				pause.once.Do(func() { close(pause.entered) })
				select {
				case <-pause.release:
				case <-ctx.Done():
					return extension.PublicAggregateView{}, ctx.Err()
				}
			}
			var offer aggregateFixtureOffer
			if err := extension.DecodeManagementData(input.PublicData, &offer); err != nil || !offer.Published {
				return extension.PublicAggregateView{}, errors.New("unavailable")
			}
			return offer.View, nil
		}},
	}
	if err := builder.ModuleWithHandlers(publicaggregate.Files, handlers); err != nil {
		t.Fatal(err)
	}
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	return registry
}
func aggregateFixtureView(sku, revision string) json.RawMessage {
	offer := aggregateFixtureOffer{Published: true, View: extension.PublicAggregateView{ApprovedRevision: revision, SourceAggregateVersion: "1", Rows: []extension.PublicAggregateRow{{ID: uuid.NewSHA1(aggregateFixtureProduct, []byte("first")), Text: sku, Money: &extension.PublicMoney{AmountMinor: "9007199254740993", Currency: "UAH", Exponent: 2}}}}}
	raw, _ := json.Marshal(offer)
	return raw
}
func applyAggregateFixture(t *testing.T, ctx context.Context, store *storage.Store, registry *extension.Registry, authority storage.ModuleManagementAuthority, record uuid.UUID, version int64, payload aggregateFixturePayload, purge bool) int64 {
	t.Helper()
	command := aggregateFixtureOwner + ".save"
	if purge {
		command = aggregateFixtureOwner + ".purge"
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	request := storage.ModuleManagementRequest{Command: command, RecordID: record, ExpectedVersion: version, RequestID: uuid.New(), Payload: raw}
	binding, _ := registry.Management(command)
	prepared, err := store.PrepareModuleManagement(ctx, authority, request, binding.Package)
	if err != nil {
		t.Fatal(err)
	}
	change, err := registry.RunManagement(ctx, command, extension.ManagementInput{SiteID: authority.SiteID, ActorID: authority.ActorID, RecordID: record, Payload: raw, Current: prepared.Snapshot})
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := store.CommitModuleManagement(ctx, prepared, change)
	if err != nil {
		t.Fatal(err)
	}
	return receipt.Version
}
