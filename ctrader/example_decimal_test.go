package ctrader_test

import (
	"fmt"
	"github.com/MetaRPC/GoCTrader/ctrader"
)

// Preserve scale when building a request and handle rejected input explicitly.
func ExampleDec() {
	amount, err := ctrader.Dec("1.2300")
	if err != nil {
		panic(err)
	}
	fmt.Println(amount.GetValue())
	_, err = ctrader.Dec("1e3")
	fmt.Println("Exponent rejected", err != nil)
	// Output:
	// 1.2300
	// Exponent rejected true
}

// Distinguish an unavailable reply value from an explicit zero.
func ExampleText() {
	missing, err := ctrader.Text(nil)
	if err != nil {
		panic(err)
	}
	zero, err := ctrader.Dec("0")
	if err != nil {
		panic(err)
	}
	value, err := ctrader.Text(zero)
	if err != nil {
		panic(err)
	}
	fmt.Printf("Missing %q, zero %q\n", missing, value)
	// Output:
	// Missing "", zero "0"
}
