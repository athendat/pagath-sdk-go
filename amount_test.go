package pagath_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/athendat/pagath-sdk-go"
)

func TestParseAmountKeepsTheDecimalText(t *testing.T) {
	for _, text := range []string{"0", "10", "10.50", "0.01", "123456789012345678901234567890.123456789"} {
		amount, err := pagath.ParseAmount(text)
		if err != nil || amount.String() != text {
			t.Fatalf("ParseAmount(%q) = %q, %v", text, amount, err)
		}
	}
}

func TestParseAmountRejectsInvalidText(t *testing.T) {
	for _, text := range []string{"", "-1", "+1", "1e3", "1E3", "1.5e2", "abc", "1,5", ".5", "5.", "01", " 1", "1 ", "NaN", "Infinity", "0x10"} {
		_, err := pagath.ParseAmount(text)
		if !errors.Is(err, pagath.ErrInvalidArgument) {
			t.Fatalf("ParseAmount(%q) returned %v, want invalid_argument", text, err)
		}
	}
}

func TestMustParseAmountPanicsOnInvalidText(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("MustParseAmount did not panic")
		}
	}()
	pagath.MustParseAmount("-5")
}

func TestAmountFromMinorUnits(t *testing.T) {
	cases := []struct {
		units int64
		scale int
		want  string
	}{
		{1050, 2, "10.50"}, {5, 2, "0.05"}, {0, 2, "0.00"}, {1050, 0, "1050"}, {7, 3, "0.007"}, {100, 1, "10.0"},
	}
	for _, tc := range cases {
		if got := pagath.AmountFromMinorUnits(tc.units, tc.scale).String(); got != tc.want {
			t.Fatalf("AmountFromMinorUnits(%d, %d) = %q, want %q", tc.units, tc.scale, got, tc.want)
		}
	}
}

func TestAmountFromMinorUnitsPanicsOnNegativeValues(t *testing.T) {
	for _, args := range [][2]int64{{-1, 2}, {1, -1}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("AmountFromMinorUnits(%d, %d) did not panic", args[0], args[1])
				}
			}()
			pagath.AmountFromMinorUnits(args[0], int(args[1]))
		}()
	}
}

func TestAmountEqualComparesByValue(t *testing.T) {
	equal := [][2]string{{"10.5", "10.50"}, {"10", "10.000"}, {"0", "0.00"}, {"25.75", "25.75"}}
	for _, pair := range equal {
		if !pagath.MustParseAmount(pair[0]).Equal(pagath.MustParseAmount(pair[1])) {
			t.Fatalf("%s should equal %s", pair[0], pair[1])
		}
	}
	different := [][2]string{{"10.5", "10.05"}, {"1", "10"}, {"100", "10.0"}, {"0.1", "1"}}
	for _, pair := range different {
		if pagath.MustParseAmount(pair[0]).Equal(pagath.MustParseAmount(pair[1])) {
			t.Fatalf("%s should not equal %s", pair[0], pair[1])
		}
	}
	if pagath.MustParseAmount("0").Equal(pagath.Amount{}) {
		t.Fatal("an unset amount equals zero")
	}
}

func TestAmountRoundTripsAsAJSONNumber(t *testing.T) {
	type payload struct {
		Amount pagath.Amount `json:"amount"`
	}
	text, err := json.Marshal(payload{pagath.MustParseAmount("0.10")})
	if err != nil || string(text) != `{"amount":0.10}` {
		t.Fatalf("Marshal = %s, %v", text, err)
	}
	var decoded payload
	if err := json.Unmarshal([]byte(`{"amount":12345678901234567890.12}`), &decoded); err != nil || decoded.Amount.String() != "12345678901234567890.12" {
		t.Fatalf("Unmarshal = %q, %v", decoded.Amount, err)
	}
	for _, invalid := range []string{`{"amount":"10.5"}`, `{"amount":1e2}`, `{"amount":-3}`} {
		if err := json.Unmarshal([]byte(invalid), &decoded); err == nil {
			t.Fatalf("Unmarshal(%s) accepted it", invalid)
		}
	}
	if _, err := json.Marshal(payload{}); err == nil {
		t.Fatal("an unset amount was serialized")
	}
}
