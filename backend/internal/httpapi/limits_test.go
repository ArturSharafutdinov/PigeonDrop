package httpapi

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/auth"
)

// A limiter that is not in all() would keep people's addresses until a restart.
func TestEveryLimiterIsPurged(t *testing.T) {
	limits := defaultLimits(time.Now)
	all, v := limits.all(), reflect.ValueOf(limits)
	for i := range v.NumField() {
		if !slices.Contains(all, v.Field(i).Interface().(*auth.Limiter)) {
			t.Errorf("%s is not purged", v.Type().Field(i).Name)
		}
	}
}
