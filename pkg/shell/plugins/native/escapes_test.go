package native

import "testing"

// Expected values were taken from bash 5.3 (printf FORMAT, printf %b and
// echo -e respectively).
func TestExpandEscapesMatchesBash(t *testing.T) {
	tests := []struct {
		mode     escapeMode
		in, want string
		stop     bool
	}{
		{escFormat, `\0101|\101|\1011|\08|\8|\c|z`, "\x081|A|A1|\x008|\\8|\\c|z", false},
		{escFormat, `\x41\x4g\xg|é\u41|\U0001F600|\e|\"|\'|\?|\z|\`, "A\x04g\\xg|éA|\U0001F600|\x1b|\"|'|?|\\z|\\", false},
		{escArg, `\0101|\101|\1011|\08|\00008|\8|\"|\?|\z|end\`, "A|A|A1|\x008|\x008|\\8|\\\"|\\?|\\z|end\\", false},
		{escArg, `a\cb`, "a", true},
		{escArg, `a\\cb`, `a\cb`, false},
		{escEcho, `\0101|\101|\08|\00008|\x41|é|\e|end\`, "A|\\101|\x008|\x008|A|é|\x1b|end\\", false},
		{escEcho, `x\cy`, "x", true},
	}
	for _, tt := range tests {
		got, stop := expandEscapes(tt.in, tt.mode)
		if got != tt.want || stop != tt.stop {
			t.Errorf("expandEscapes(%q, %d) = %q, %v; want %q, %v", tt.in, tt.mode, got, stop, tt.want, tt.stop)
		}
	}
}
