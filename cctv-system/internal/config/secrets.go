package config

import (
	"bufio"
	"os"
	"strings"
)

// LoadEnvFile loads a .env file into the process environment.
// Existing environment variables are NOT overwritten (dotenv semantics).
//
// Supported syntax:
//   - KEY=VALUE
//   - KEY="VALUE"        (double-quoted; quotes stripped)
//   - KEY='VALUE'        (single-quoted; quotes stripped)
//   - export KEY=VALUE   (leading "export " ignored)
//   - # comment lines    (ignored)
//   - blank lines        (ignored)
//
// Inline comments after values are NOT stripped (values are taken verbatim
// after quote removal, consistent with most dotenv tooling).
func LoadEnvFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil // .env is optional
		}
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		// Skip blank lines and comments.
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		// Strip optional leading "export ".
		line = strings.TrimPrefix(line, "export ")
		line = strings.TrimSpace(line)

		idx := strings.IndexByte(line, '=')
		if idx < 0 {
			continue
		}

		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])

		// Strip surrounding double-quotes.
		if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
			val = val[1 : len(val)-1]
		}
		// Strip surrounding single-quotes.
		if len(val) >= 2 && val[0] == '\'' && val[len(val)-1] == '\'' {
			val = val[1 : len(val)-1]
		}

		if key == "" {
			continue
		}

		// Don't overwrite values already in the environment.
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, val)
		}
	}
	return scanner.Err()
}
