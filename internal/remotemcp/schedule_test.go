package remotemcp

import "testing"

func TestScheduleArguments(t *testing.T) {
	fields, _ := scheduleInputFields("schedule")
	end := fields["end_at"].(map[string]any)
	types, ok := end["type"].([]string)
	if !ok || len(types) != 2 || types[0] != "string" || types[1] != "null" {
		t.Fatal("end_at schema does not allow null")
	}
	id := `"11111111-1111-4111-8111-111111111111"`
	valid := []struct{ op, raw string }{{"getSchedule", `{"content_id":` + id + `}`}, {"cancelSchedule", `{"content_id":` + id + `,"expected_generation":1}`}, {"schedule", `{"content_id":` + id + `,"if_match":"\"1\"","expected_generation":0,"due_at":"2030-01-01T00:00:00Z"}`}}
	for _, tc := range valid {
		if _, err := parseScheduleArguments(tc.op, []byte(tc.raw)); err != nil {
			t.Errorf("%s: %v", tc.op, err)
		}
	}
	if _, err := parseScheduleArguments("schedule", []byte(`{"content_id":`+id+`,"if_match":"x","expected_generation":0,"due_at":"2030-01-01T00:00:00Z","end_at":null}`)); err != nil {
		t.Fatal(err)
	}
	invalid := []struct{ op, raw string }{{"getSchedule", `{"content_id":` + id + `,"expected_generation":0}`}, {"cancelSchedule", `{"content_id":` + id + `,"expected_generation":null}`}, {"schedule", `{"content_id":` + id + `,"if_match":"x","expected_generation":0,"expected_generation":1,"due_at":"2030-01-01T00:00:00Z"}`}}
	for _, tc := range invalid {
		if _, err := parseScheduleArguments(tc.op, []byte(tc.raw)); err == nil {
			t.Errorf("accepted %s", tc.raw)
		}
	}
}
