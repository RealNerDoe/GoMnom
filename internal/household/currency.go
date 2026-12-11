// SPDX-License-Identifier: MPL-2.0

package household

import "golang.org/x/text/currency"

// ValidCurrency reports whether code is an ISO 4217 currency code.
func ValidCurrency(code string) bool {
	if len(code) != 3 {
		return false
	}
	u, err := currency.ParseISO(code)
	return err == nil && u.String() == code
}

// CurrencyDecimals is the number of decimals of the currency's smallest
// unit (2 for EUR, 0 for JPY).
func CurrencyDecimals(code string) int {
	u, err := currency.ParseISO(code)
	if err != nil {
		return 2
	}
	scale, _ := currency.Standard.Rounding(u)
	return scale
}
