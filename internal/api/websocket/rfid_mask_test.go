package websocket

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMaskIdTag(t *testing.T) {
	cases := map[string]string{
		"":             "",
		"A":            "••••",
		"9A32":         "••••",
		"19A32":        "••••9A32",
		"04A1B2C39A32": "••••9A32",
		"ÄÖÜßéè":       "••••Üßéè",
	}
	for in, want := range cases {
		assert.Equal(t, want, maskIdTag(in), in)
	}
}

// The texts are the evsys formats (master 9c58981) with a tag put in.
func TestMaskIdTags(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"1.6 Authorize", "id tag: 04A1B2C39A32; status: Accepted", "id tag: ••••9A32; status: Accepted"},
		{"1.6 Authorize, short tag", "id tag: AB1; status: Invalid", "id tag: ••••; status: Invalid"},
		{"1.6 Authorize, empty tag", "id tag: ; status: Invalid", "id tag: ; status: Invalid"},
		{"1.6 RemoteStartTransaction", "remote start transaction on connector: 1; for id: USERTAG12345",
			"remote start transaction on connector: 1; for id: ••••2345"},
		{"2.0.1 Authorize", "v2.0.1: idToken=04A1B2C39A32 (ISO14443)", "v2.0.1: idToken=••••9A32 (ISO14443)"},
		{"2.0.1 Authorize, empty type", "v2.0.1: idToken=04A1B2C39A32 ()", "v2.0.1: idToken=••••9A32 ()"},
		{"2.0.1 Authorize, short tag", "v2.0.1: idToken=1234 (Local)", "v2.0.1: idToken=•••• (Local)"},

		// Texts without a tag are left alone, ids and hex strings included.
		{"StopTransaction", "stopped transaction 1234 Local", "stopped transaction 1234 Local"},
		{"StatusNotification", "connector 1: Charging", "connector 1: Charging"},
		{"TransactionEvent", "v2.0.1: type=Started, trigger=Authorized, txId=0A1B2C3D4E5F",
			"v2.0.1: type=Started, trigger=Authorized, txId=0A1B2C3D4E5F"},
		{"RequestStartTransaction", "v2.0.1: connector=1", "v2.0.1: connector=1"},
		{"not anchored", "x id tag: 04A1B2C39A32; status: Accepted", "x id tag: 04A1B2C39A32; status: Accepted"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, maskIdTags(tc.in))
		})
	}
}
