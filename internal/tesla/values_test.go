package tesla

import "testing"

func TestBusyOf(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{
			name: "idle parked",
			raw:  `{"response": {"climate_state": {"is_climate_on": false, "is_preconditioning": false}, "vehicle_state": {"is_user_present": false, "sentry_mode": false, "locked": true, "df": 0, "dr": 0, "pf": 0, "pr": 0, "ft": 0, "rt": 0}}}`,
			want: false,
		},
		{
			name: "user present",
			raw:  `{"response": {"vehicle_state": {"is_user_present": true}}}`,
			want: true,
		},
		{
			name: "driver door open",
			raw:  `{"response": {"vehicle_state": {"df": 1}}}`,
			want: true,
		},
		{
			name: "rear trunk open",
			raw:  `{"response": {"vehicle_state": {"rt": 2}}}`,
			want: true,
		},
		{
			name: "hood open",
			raw:  `{"response": {"vehicle_state": {"ft": 1}}}`,
			want: true,
		},
		{
			name: "passenger doors open",
			raw:  `{"response": {"vehicle_state": {"pf": 1}}}`,
			want: true,
		},
		{
			name: "rear doors open",
			raw:  `{"response": {"vehicle_state": {"dr": 1}}}`,
			want: true,
		},
		{
			name: "rear passenger door open",
			raw:  `{"response": {"vehicle_state": {"pr": 1}}}`,
			want: true,
		},
		{
			name: "climate on",
			raw:  `{"response": {"climate_state": {"is_climate_on": true}}}`,
			want: true,
		},
		{
			name: "preconditioning on",
			raw:  `{"response": {"climate_state": {"is_preconditioning": true}}}`,
			want: true,
		},
		{
			name: "sentry mode on",
			raw:  `{"response": {"vehicle_state": {"sentry_mode": true}}}`,
			want: true,
		},
		{
			name: "unlocked only",
			raw:  `{"response": {"vehicle_state": {"locked": false, "df": 0}}}`,
			want: false,
		},
		{
			name: "windows vented only",
			raw:  `{"response": {"vehicle_state": {"fd_window": 1, "fp_window": 2, "locked": true}}}`,
			want: false,
		},
		{
			name: "nil response",
			raw:  `{"response": null}`,
			want: false,
		},
		{
			name: "invalid json",
			raw:  `{not json`,
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := BusyOf([]byte(tt.raw)); got != tt.want {
				t.Errorf("BusyOf() = %v, want %v", got, tt.want)
			}
		})
	}
}
