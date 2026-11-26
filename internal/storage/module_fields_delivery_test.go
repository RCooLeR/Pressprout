package storage

import "testing"

func TestProjectedInteger(t *testing.T) {
	for _, test := range []struct {
		data string
		want int64
	}{
		{`{"minutes":1,"words":5,"internal":"private"}`, 1},
		{`{"minutes":1000000}`, 1000000},
		{`{"minutes":1000001}`, 0},
		{`{"minutes":0}`, 0},
		{`{"minutes":"12"}`, 0},
		{`{"minutes":false}`, 0},
		{`{"minutes":null}`, 0},
		{`{"minutes":1e2}`, 0},
		{`{"minutes":1.5}`, 0},
		{`{"minutes":999999999999999999999999999}`, 0},
		{`{"minutes":1,"minutes":2}`, 0},
		{`{"Minutes":2}`, 0},
		{`{"nested":{"minutes":2}}`, 0},
		{`[{"minutes":2}]`, 0},
	} {
		value, ok := projectedInteger([]byte(test.data), "minutes")
		if ok != (test.want != 0) || ok && value != test.want {
			t.Errorf("%s yielded %d, %t", test.data, value, ok)
		}
	}
}
