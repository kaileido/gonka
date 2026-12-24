package bridge

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSafeUint8FromUint32(t *testing.T) {
	tests := []struct {
		name    string
		input   uint32
		want    uint8
		wantErr bool
	}{
		{"zero", 0, 0, false},
		{"one", 1, 1, false},
		{"255", 255, 255, false},
		{"256", 256, 0, true},
		{"MaxUint32", math.MaxUint32, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := safeUint8FromUint32(tt.input)
			if tt.wantErr {
				require.Error(t, err)
				require.Equal(t, uint8(0), got)
			} else {
				require.NoError(t, err)
				require.Equal(t, tt.want, got)
			}
		})
	}
}
