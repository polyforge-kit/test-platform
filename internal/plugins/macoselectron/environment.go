package macoselectron

import "strings"

var childEnvironmentAllowlist = map[string]struct{}{
	"PATH":                    {},
	"HOME":                    {},
	"TMPDIR":                  {},
	"TMP":                     {},
	"TEMP":                    {},
	"LANG":                    {},
	"LC_ALL":                  {},
	"TZ":                      {},
	"USER":                    {},
	"LOGNAME":                 {},
	"SHELL":                   {},
	"__CF_USER_TEXT_ENCODING": {},
}

func sanitizedEnvironment(environment []string) []string {
	sanitized := make([]string, 0, len(childEnvironmentAllowlist))
	for _, entry := range environment {
		name, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if _, allowed := childEnvironmentAllowlist[name]; allowed {
			sanitized = append(sanitized, entry)
		}
	}
	return sanitized
}
