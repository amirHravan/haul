package core

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/dustin/go-humanize"
)

var rateSyntax = regexp.MustCompile(`^(([0-9]+|[0-9]{1,3}(,[0-9]{3})+)(\.[0-9]*)?|\.[0-9]+)\s*[a-z]*(/s)?$`)

// ParseRate accepts byte rates and decimal megabits per second. Only explicit
// zero disables a cap. A global cap must be divisible into two nonzero budgets.
func ParseRate(input string) (int64, error) {
	s := strings.ToLower(strings.TrimSpace(input))
	invalid := errors.New("use 500 KiB/s, 2 MiB/s, 8 Mbps or 0")
	if !rateSyntax.MatchString(s) {
		return 0, invalid
	}
	s = strings.ReplaceAll(s, ",", "")
	if strings.HasSuffix(s, "mbps") {
		n, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(s, "mbps")), 64)
		if err == nil && n >= 0 && n <= float64(1<<62)/125000 && (n == 0 && !strings.ContainsAny(s, "123456789") || n*125000 >= 2) {
			return int64(n * 125000), nil
		}
		return 0, invalid
	}
	s = strings.TrimSpace(strings.TrimSuffix(s, "/s"))
	n, err := humanize.ParseBytes(s)
	if err != nil || n == 1 || n > 1<<62 || n == 0 && strings.ContainsAny(s, "123456789") {
		return 0, invalid
	}
	return int64(n), nil
}
