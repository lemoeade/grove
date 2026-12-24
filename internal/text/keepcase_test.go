package text

import "testing"

func TestKeepCase(t *testing.T) {
	for _, c := range []struct{ found, repl, want string }{
		{"discount", "rebate", "rebate"},
		{"Discount", "rebate", "Rebate"},
		{"DISCOUNT", "rebate", "REBATE"},
		{"discount", "Rebate", "rebate"},
		{"discount", "priceCut", "priceCut"}, // 首字母后面的照写的来
		{"Discount", "priceCut", "PriceCut"},
		{"DISCOUNT", "priceCut", "PRICECUT"},
		{"discount", "REBATE", "rebate"},
		{"Discount", "REBATE", "Rebate"},
		{"A", "rebate", "Rebate"}, // 一个字母看不出是全大写
		{"MAX_DISCOUNT", "max_rebate", "MAX_REBATE"},
		{"Max-Discount", "min-rebate", "Min-Rebate"},
		{"max-Discount", "min-rebate", "min-Rebate"},
		{"MAX-discount", "min-rebate", "MIN-rebate"},
		{"Max-Discount", "rebate", "Rebate"}, // 段数对不上：只看首字母
		{"_Discount", "rebate", "Rebate"},
		{"Discount", "_rebate", "_Rebate"},
		{"Été", "hiver", "Hiver"},
		{"42", "Rebate", "Rebate"},
		{"折扣", "Rebate", "Rebate"},
		{"Discount", "回扣", "回扣"},
		{"Discount", "", ""},
	} {
		if got := KeepCase(c.found, c.repl); got != c.want {
			t.Errorf("KeepCase(%q, %q) = %q，应当是 %q", c.found, c.repl, got, c.want)
		}
	}
}
