package remotemcp

import "testing"

func TestFormSubmissionToolArguments(t *testing.T) {
	for _, test := range []struct {
		op, raw string
		valid   bool
	}{
		{"listFormSubmissions", `{}`, true},
		{"listFormSubmissions", `null`, false},
		{"listFormSubmissions", `{"limit":100}`, true},
		{"listFormSubmissions", `{"limit":101}`, false},
		{"listFormSubmissions", `{"limit":1,"limit":2}`, false},
		{"listFormSubmissions", `{"limit":null}`, false},
		{"listFormSubmissions", `{"site_id":"other"}`, false},
		{"listFormSubmissions", `{"form_key":"contact","start":"2026-10-01","end":"2026-11-01"}`, true},
		{"listFormSubmissions", `{"form_key":""}`, false},
		{"listFormSubmissions", `{"start":null}`, false},
		{"getFormSubmission", `{"form_key":"contact","submission_id":"2c56942b-df36-4211-ae68-64a5bfdb4d91"}`, true},
		{"getFormSubmission", `{"form_key":"contact","submission_id":"00000000-0000-0000-0000-000000000000"}`, false},
		{"getFormSubmission", `{"form_key":"contact","submission_id":"2c56942b-df36-4211-ae68-64a5bfdb4d91","admin_email":"private@example.test"}`, false},
		{"getFormSubmission", `{"form_key":"contact","submission_id":"2c56942b-df36-4211-ae68-64a5bfdb4d91","limit":1}`, false},
		{"getFormSubmission", `{"form_key":"Contact","submission_id":"2c56942b-df36-4211-ae68-64a5bfdb4d91"}`, false},
		{"getFormSubmission", `{"form_key":null,"submission_id":"2c56942b-df36-4211-ae68-64a5bfdb4d91"}`, false},
	} {
		_, err := parseFormSubmissionInput(test.op, []byte(test.raw))
		if (err == nil) != test.valid {
			t.Fatalf("%s %s: %v", test.op, test.raw, err)
		}
	}
}

func TestPublicFormToolArguments(t *testing.T) {
	in, ok := decodeTool[publicFormInput]([]byte(`{"key":"contact","expected_version":2,"title":"New title","locale":"en","enabled":true,"type_id":"2c56942b-df36-4211-ae68-64a5bfdb4d91","field_ids":["2c56942b-df36-4211-ae68-64a5bfdb4d92"]}`), 32<<10)
	if !ok || in.Key != "contact" || in.ExpectedVersion != 2 || in.ClearNotification || in.Notification != nil || len(in.FieldIDs) != 1 {
		t.Fatal("title edit changed delivery")
	}
	in, ok = decodeTool[publicFormInput]([]byte(`{"notification_action":{"key":"desk","version":3}}`), 32<<10)
	if !ok || in.Notification == nil || in.Notification.Key != "desk" || in.Notification.Version != 3 {
		t.Fatal("missing notification action")
	}
}
