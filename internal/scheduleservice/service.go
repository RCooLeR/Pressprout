package scheduleservice

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

const InputLimit = 8 << 10
const OutputLimit = 64 << 10

type Input struct {
	Action                        string     `json:"action"`
	ExpectedGeneration            int64      `json:"expected_generation"`
	ExpectedPublicRevision        int64      `json:"expected_public_revision"`
	ExpectedPublicationGeneration int64      `json:"expected_publication_generation"`
	Revision                      int64      `json:"revision"`
	Path                          string     `json:"path"`
	Visibility                    string     `json:"visibility"`
	DueAt                         time.Time  `json:"due_at"`
	EndAt                         *time.Time `json:"end_at"`
	Timezone                      string     `json:"timezone"`
}

func (in Input) Storage(host uuid.UUID, version int64) storage.ScheduleInput {
	return storage.ScheduleInput{PublishInput: storage.PublishInput{PublicationChange: storage.PublicationChange{ExpectedVersion: version}, HostID: host, Revision: in.Revision, Path: in.Path, Visibility: in.Visibility}, Action: in.Action, ExpectedGeneration: in.ExpectedGeneration, ExpectedPublicRevision: in.ExpectedPublicRevision, ExpectedPublicationGeneration: in.ExpectedPublicationGeneration, DueAt: in.DueAt, EndAt: in.EndAt, Timezone: in.Timezone}
}
func EncodeAndFence(ctx context.Context, s *storage.Store, result storage.ScheduleOperationResult) ([]byte, error) {
	var b bytes.Buffer
	encodeErr := json.NewEncoder(&b).Encode(result.Schedule)
	if err := s.FenceScheduleRelease(ctx, result.Access); err != nil {
		return nil, err
	}
	if encodeErr != nil {
		return nil, encodeErr
	}
	if b.Len() > OutputLimit {
		return nil, storage.ErrInvalid
	}
	return b.Bytes(), nil
}
