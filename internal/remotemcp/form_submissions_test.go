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
