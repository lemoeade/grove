//go:build !darwin

package words

// cut 把一串中日韩的字分成词：这个系统上没有接分词，一个字一个词。
func cut(s string) []int { return chars(s) }
