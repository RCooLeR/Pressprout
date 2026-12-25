// Package seowriteservice shares native SEO mutations between Desk, keys and MCP.
package seowriteservice

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/seoreadservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const PatchBodyLimit = 16 << 10
const FocusBodyLimit = 320 << 10
const SettingsBodyLimit = 512 << 10

// A native 1024-byte article title and 2304 bytes of SEO strings can expand
// sixfold under HTML JSON escaping, besides the bounded metadata envelope.
const PatchResultLimit = 32 << 10

func BodyLimit(op string) int64 {
	switch op {
	case "saveEditorialSEO":
		return PatchBodyLimit
	case "setArticleSEOFocus":
		return FocusBodyLimit
	case "setSiteSEOSettings":
		return SettingsBodyLimit
	}
	return 0
}
func ResultLimit(op string) int {
	switch op {
	case "saveEditorialSEO":
		return PatchResultLimit
	case "setArticleSEOFocus":
		return seoreadservice.FocusLimit
	case "setSiteSEOSettings":
		return seoreadservice.SettingsLimit
	}
	return 0
}

type InputError struct{ Detail string }

func (e *InputError) Error() string { return e.Detail }
func Parse(op string, raw []byte) (storage.SEOWriteInput, error) {
	var result storage.SEOWriteInput
	if len(raw) == 0 || int64(len(raw)) > BodyLimit(op) {
		return result, &InputError{"Supply one bounded SEO settings object."}
	}
	switch op {
	case "saveEditorialSEO":
		var patch *content.EditorialSEOPatch
		if jsonv2.Unmarshal(raw, &patch, jsonv2.RejectUnknownMembers(true)) != nil || patch == nil {
			return result, &InputError{"Supply selected SEO fields as strings or booleans."}
		}
		result.Patch = *patch
	case "setArticleSEOFocus":
		var input *struct {
			Phrases []*string       `json:"phrases"`
			Related json.RawMessage `json:"related"`
		}
		if jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil || input.Phrases == nil {
			return result, &InputError{"Supply phrases as an array of strings."}
		}
		for _, phrase := range input.Phrases {
			if phrase == nil {
				return result, &InputError{"Supply phrases as an array of strings."}
			}
			result.Focus.Phrases = append(result.Focus.Phrases, *phrase)
		}
		if result.Focus.Phrases == nil {
			result.Focus.Phrases = []string{}
		}
		if input.Related != nil {
			result.ReplaceRelated = true
			var related [][]*string
			if jsonv2.Unmarshal(input.Related, &related) != nil || related == nil {
				return result, &InputError{"Supply related phrases as an array of phrase groups."}
			}
			for _, group := range related {
				if group == nil {
					return result, &InputError{"Supply each related phrase group as an array of strings."}
				}
				phrases := []string{}
				for _, phrase := range group {
					if phrase == nil {
						return result, &InputError{"Supply each related phrase group as an array of strings."}
					}
					phrases = append(phrases, *phrase)
				}
				result.Focus.Related = append(result.Focus.Related, phrases)
			}
		}
	case "setSiteSEOSettings":
		var settings *content.SiteSEO
		if jsonv2.Unmarshal(raw, &settings, jsonv2.RejectUnknownMembers(true)) != nil || settings == nil {
			return result, &InputError{"Supply one SEO settings object with known fields."}
		}
		result.Settings = *settings
	default:
		return result, storage.ErrEditorialCredentials
	}
	return result, nil
}
func EncodeAndFence(ctx context.Context, s *storage.Store, result storage.SEOWriteResult, op string, data any) ([]byte, error) {
	body, err := json.Marshal(data)
	if fence := s.FenceOperationRelease(ctx, result.Release); fence != nil {
		return nil, fence
	}
	if err != nil {
		return nil, err
	}
	if limit := ResultLimit(op); limit < 1 || len(body) > limit {
		return nil, storage.ErrInvalid
	}
	return body, nil
}
