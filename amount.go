package pagath

import (
	"regexp"
	"strconv"
	"strings"
)

// Amount is an exact, non-negative decimal amount, backed by its decimal text. It
// serializes as a JSON number with that same text, so no floating-point rounding
// happens on the way. It has no arithmetic: convert it with [Amount.String] to your
// decimal library when you need to calculate.
//
// The zero value is an amount that was not set; Pagath requires one when it is sent.
type Amount struct {
	text string
}

var amountFormat = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]+)?$`)

// ParseAmount parses a decimal amount such as "10.50". It rejects negative amounts,
// exponents, signs, leading zeros and anything that is not a plain decimal number,
// with an [*Error] of code invalid_argument.
func ParseAmount(text string) (Amount, error) {
	if !amountFormat.MatchString(text) {
		return Amount{}, invalidArgument("'" + text + "' is not a valid amount: use a non-negative decimal number such as 10.50, without exponent.")
	}
	return Amount{text: text}, nil
}

// MustParseAmount is like [ParseAmount] but panics if the text is not a valid amount.
// Use it for literal amounts in code and tests.
func MustParseAmount(text string) Amount {
	amount, err := ParseAmount(text)
	if err != nil {
		panic(err)
	}
	return amount
}

// AmountFromMinorUnits returns the amount of units minor units with scale decimal
// places: AmountFromMinorUnits(1050, 2) is 10.50. It panics if units or scale is negative.
func AmountFromMinorUnits(units int64, scale int) Amount {
	if units < 0 || scale < 0 {
		panic("pagath: AmountFromMinorUnits needs non-negative units and scale")
	}
	digits := strconv.FormatInt(units, 10)
	if scale == 0 {
		return Amount{text: digits}
	}
	if len(digits) <= scale {
		digits = strings.Repeat("0", scale-len(digits)+1) + digits
	}
	point := len(digits) - scale
	return Amount{text: digits[:point] + "." + digits[point:]}
}

// String returns the decimal text of the amount, as it was parsed or received; the
// empty string for an amount that was not set.
func (a Amount) String() string { return a.text }

// Equal reports whether both amounts have the same value: 10.5 equals 10.50.
func (a Amount) Equal(other Amount) bool { return a.canonical() == other.canonical() }

// canonical is the text without trailing fractional zeros.
func (a Amount) canonical() string {
	if !strings.Contains(a.text, ".") {
		return a.text
	}
	return strings.TrimSuffix(strings.TrimRight(a.text, "0"), ".")
}

// MarshalJSON writes the amount as a JSON number with its exact text. An amount that
// was not set is an error.
func (a Amount) MarshalJSON() ([]byte, error) {
	if a.text == "" {
		return nil, invalidArgument("the amount is required.")
	}
	return []byte(a.text), nil
}

// UnmarshalJSON reads a JSON number with the format [ParseAmount] accepts. A JSON null
// leaves the amount unset.
func (a *Amount) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return nil
	}
	parsed, err := ParseAmount(string(data))
	if err != nil {
		return err
	}
	*a = parsed
	return nil
}
