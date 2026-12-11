package dagconfig

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// whitepaperPath is docs/whitepaper.md, relative to this package.
var whitepaperPath = filepath.Join("..", "..", "docs", "whitepaper.md")

const (
	whitepaperParamsBegin = "<!-- whitepaper-params:begin -->"
	whitepaperParamsEnd   = "<!-- whitepaper-params:end -->"
)

// TestWhitepaperParameters pins the parameter table in Appendix A of docs/whitepaper.md to
// MainnetParams. Each row names a Params field in backticks in its first column and gives that
// field's value, as fmt.Sprint prints it, in its second. A mainnet parameter change that leaves
// the whitepaper behind fails here, so the paper is updated in the same change.
func TestWhitepaperParameters(t *testing.T) {
	file, err := os.Open(whitepaperPath)
	if err != nil {
		t.Fatalf("open %s: %v", whitepaperPath, err)
	}
	defer file.Close()

	params := reflect.ValueOf(MainnetParams)
	inTable := false
	rows := 0
	scanner := bufio.NewScanner(file)
	for line := 1; scanner.Scan(); line++ {
		text := strings.TrimSpace(scanner.Text())
		switch {
		case text == whitepaperParamsBegin:
			inTable = true
			continue
		case text == whitepaperParamsEnd:
			inTable = false
			continue
		case !inTable:
			continue
		}

		cells := strings.Split(strings.Trim(text, "|"), "|")
		if len(cells) < 2 {
			continue
		}
		name := strings.TrimSpace(cells[0])
		if !strings.HasPrefix(name, "`") || !strings.HasSuffix(name, "`") {
			continue // header and separator rows
		}
		name = strings.Trim(name, "`")
		documented := strings.TrimSpace(cells[1])

		field := params.FieldByName(name)
		if !field.IsValid() {
			t.Errorf("%s:%d: dagconfig.Params has no field %s", whitepaperPath, line, name)
			continue
		}
		if actual := fmt.Sprint(field.Interface()); actual != documented {
			t.Errorf("%s:%d: %s is documented as %s, but MainnetParams.%s is %s; update the whitepaper",
				whitepaperPath, line, name, documented, name, actual)
		}
		rows++
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("read %s: %v", whitepaperPath, err)
	}
	if rows == 0 {
		t.Fatalf("%s has no parameter rows between %s and %s", whitepaperPath, whitepaperParamsBegin, whitepaperParamsEnd)
	}
}
