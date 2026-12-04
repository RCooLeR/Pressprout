package diagnosticsservice

import (
	"context"
	"encoding/json"
	"pressprout/internal/storage"
)

const ResponseLimit = 1 << 20

type Service struct {
	Store   *storage.Store
	Crawler *CrawlerReadinessReport
}
type Result struct {
	Data    any
	Release storage.OperationRelease
}

func (s Service) Read(ctx context.Context, a storage.OperationAuthority, operation string) (Result, error) {
	if operation != "getSiteHealth" && operation != "getCrawlerReadiness" {
		return Result{}, storage.ErrInvalid
	}
	proof, err := s.Store.PrepareSiteOperation(ctx, a, operation)
	if err != nil {
		return Result{}, err
	}
	fail := func(err error) (Result, error) {
		if fence := s.Store.FenceOperationRelease(ctx, proof); fence != nil {
			return Result{}, fence
		}
		return Result{}, err
	}
	result := Result{Release: proof}
	if operation == "getSiteHealth" {
		result.Data, err = s.Store.DatabaseHealth(ctx)
		if err != nil {
			return fail(err)
		}
	} else {
		if s.Crawler == nil {
			return fail(storage.ErrNotFound)
		}
		report := *s.Crawler
		if report.Runtime != nil {
			runtime := *report.Runtime
			runtime.ConfiguredRoutes = append([]ConfiguredCrawlerRoute{}, runtime.ConfiguredRoutes...)
			report.Runtime = &runtime
		}
		result.Data = report
	}
	return result, nil
}
func (s Service) EncodeAndFence(ctx context.Context, result Result) ([]byte, error) {
	body, err := json.Marshal(result.Data)
	if fence := s.Store.FenceOperationRelease(ctx, result.Release); fence != nil {
		return nil, fence
	}
	if err != nil {
		return nil, err
	}
	if len(body) > ResponseLimit {
		return nil, storage.ErrInvalid
	}
	return body, nil
}
