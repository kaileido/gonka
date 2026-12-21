package bridge

import (
	"fmt"
	"math"
)

// safeUint8FromUint32 converts uint32 to uint8, returning error if the value
// exceeds MaxUint8.
func safeUint8FromUint32(v uint32) (uint8, error) {
	if v > math.MaxUint8 {
		return 0, fmt.Errorf("uint32 value %d overflows uint8 range [0, %d]", v, math.MaxUint8)
	}
	return uint8(v), nil
}
