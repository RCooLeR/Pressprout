// Package consentservice shares consent settings and history across administrative transports.
package consentservice

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/RCooLeR/consent"
	"pressprout/internal/rendering"
	"pressprout/internal/storage"
)

const ResponseLimit = 8 << 20

type Service struct {
	Store        *storage.Store
	CurrentTheme func(context.Context) (*rendering.Renderer, error)
}
type Input struct {
	Enabled              *bool                     `json:"enabled"`
	Notices              map[string]consent.Notice `json:"notices"`
	ChoiceTTLDays        int                       `json:"choice_ttl_days"`
	ReceiptRetentionDays int                       `json:"receipt_retention_days"`
	Services             []consent.Service         `json:"services"`
	Regional             *consent.RegionalPolicy   `json:"regional"`
	// Vendors is optional; omitting it, or sending null, stores basic mode.
	Vendors *consent.VendorSettings `json:"vendors"`
}

func (i Input) Setting() (storage.ConsentSetting, error) {
	if i.Enabled == nil {
		return storage.ConsentSetting{}, storage.ErrInvalid
	}
	return storage.ConsentSetting{Enabled: *i.Enabled, Notices: i.Notices, ChoiceTTLDays: i.ChoiceTTLDays, ReceiptRetentionDays: i.ReceiptRetentionDays, Services: i.Services, Regional: i.Regional, Vendors: i.Vendors}, nil
}

type Settings struct {
	storage.ConsentSetting
	Policy             consent.Policy `json:"policy"`
	DefaultArticleSlot string         `json:"default_article_slot"`
}
type Policies struct {
	Policies []consent.Policy `json:"policies"`
}
type Receipts struct {
	Receipts []storage.ConsentReceiptSummary `json:"receipts"`
}
type Result[T any] struct {
	Data    T
	Release storage.OperationRelease
}

func (s Service) settings(ctx context.Context, setting storage.ConsentSetting, policy consent.Policy) Settings {
	slot := "unknown"
	if s.CurrentTheme != nil {
		if theme, err := s.CurrentTheme(ctx); err == nil && theme != nil {
			if present, err := theme.DefaultConsentSlot(); err == nil {
				slot = "missing"
				if present {
					slot = "present"
				}
			}
		}
	}
	return Settings{ConsentSetting: setting, Policy: policy, DefaultArticleSlot: slot}
}
func (s Service) Read(ctx context.Context, a storage.OperationAuthority) (Result[Settings], error) {
	proof, err := s.Store.PrepareSiteOperation(ctx, a, "getConsentSettings")
	if err != nil {
		return Result[Settings]{}, err
	}
	setting, policy, err := s.Store.ConsentPolicy(ctx, a.SiteID)
	if err != nil {
		if e := s.Store.FenceOperationRelease(ctx, proof); e != nil {
			return Result[Settings]{}, e
		}
		return Result[Settings]{}, err
	}
	return Result[Settings]{Data: s.settings(ctx, setting, policy), Release: proof}, nil
}
func (s Service) HistoryPolicies(ctx context.Context, a storage.OperationAuthority) (Result[Policies], error) {
	proof, err := s.Store.PrepareSiteOperation(ctx, a, "getConsentPolicies")
	if err != nil {
		return Result[Policies]{}, err
	}
	data, err := s.Store.ConsentPolicies(ctx, a.SiteID)
	if err != nil {
		if e := s.Store.FenceOperationRelease(ctx, proof); e != nil {
			return Result[Policies]{}, e
		}
		return Result[Policies]{}, err
	}
	return Result[Policies]{Data: Policies{Policies: data}, Release: proof}, nil
}
func (s Service) HistoryReceipts(ctx context.Context, a storage.OperationAuthority) (Result[Receipts], error) {
	proof, err := s.Store.PrepareSiteOperation(ctx, a, "getConsentReceipts")
	if err != nil {
		return Result[Receipts]{}, err
	}
	data, err := s.Store.ConsentReceipts(ctx, a.SiteID)
	if err != nil {
		if e := s.Store.FenceOperationRelease(ctx, proof); e != nil {
			return Result[Receipts]{}, e
		}
		return Result[Receipts]{}, err
	}
	return Result[Receipts]{Data: Receipts{Receipts: data}, Release: proof}, nil
}
func (s Service) Write(ctx context.Context, a storage.OperationAuthority, expected int64, input storage.ConsentSetting) (Result[Settings], bool, error) {
	result, err := s.Store.WriteOperationConsent(ctx, a, expected, input)
	if err != nil {
		return Result[Settings]{}, false, err
	}
	return Result[Settings]{Data: s.settings(ctx, result.Setting, result.Policy), Release: result.Release}, result.Conflict, nil
}
func encodeHistory[T any](name string, items []T) ([]byte, error) {
	var out bytes.Buffer
	out.WriteString(`{"` + name + `":[`)
	for index, item := range items {
		encoded, err := json.Marshal(item)
		if err != nil {
			return nil, err
		}
		separator := 0
		if index != 0 {
			separator = 1
		}
		if len(encoded)+separator+out.Len()+2 > ResponseLimit {
			return nil, storage.ErrInvalid
		}
		if separator != 0 {
			out.WriteByte(',')
		}
		out.Write(encoded)
	}
	out.WriteString(`]}`)
	return out.Bytes(), nil
}
func encodeData(data any) ([]byte, error) {
	switch value := data.(type) {
	case Policies:
		return encodeHistory("policies", value.Policies)
	case Receipts:
		return encodeHistory("receipts", value.Receipts)
	default:
		return json.Marshal(data)
	}
}
func EncodeAndFence[T any](ctx context.Context, s Service, result Result[T]) ([]byte, error) {
	body, encodeErr := encodeData(result.Data)
	if err := s.Store.FenceOperationRelease(ctx, result.Release); err != nil {
		return nil, err
	}
	if encodeErr != nil {
		return nil, encodeErr
	}
	if len(body) > ResponseLimit {
		return nil, storage.ErrInvalid
	}
	return body, nil
}
