package editorialservice

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// HTMLConversion is a converted fragment and the authority that releases it.
type HTMLConversion struct {
	Data    importer.HTMLConversion
	Release storage.OperationRelease
}

// ConvertHTML turns an HTML fragment into a native document for a credential
// that may edit content. Nothing is saved: the caller stores the body through
// Create or a draft save, which check it again. A mapped version that is not
// an image the credential can place returns ErrMediaReferenceUnavailable.
func (s Service) ConvertHTML(ctx context.Context, a storage.OperationAuthority, in importer.HTMLFragmentRequest) (HTMLConversion, error) {
	release, err := s.Store.PrepareHTMLConversion(ctx, a)
	if err != nil {
		return HTMLConversion{}, err
	}
	conversion, err := importer.ConvertHTMLFragment(in.HTML, in.Images)
	if err != nil {
		return HTMLConversion{}, err
	}
	if len(in.Images) > 0 {
		versions := make([]uuid.UUID, 0, len(in.Images))
		for _, image := range in.Images {
			versions = append(versions, image.VersionID)
		}
		available, err := s.Store.EditorialImagesAvailable(ctx, a.SiteID, versions, release.PlacesPrivateImages())
		if err != nil {
			return HTMLConversion{}, err
		}
		if !available {
			return HTMLConversion{}, storage.ErrMediaReferenceUnavailable
		}
	}
	return HTMLConversion{Data: conversion, Release: release}, nil
}

// EncodeConversionAndFence encodes a conversion and checks its credential
// again before release.
func (s Service) EncodeConversionAndFence(ctx context.Context, result HTMLConversion) ([]byte, error) {
	body, err := json.Marshal(result.Data)
	if fence := s.Store.FenceOperationRelease(ctx, result.Release); fence != nil {
		return nil, fence
	}
	return body, err
}
