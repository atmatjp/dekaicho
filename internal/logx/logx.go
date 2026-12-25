// Package logx は標準エラー出力へのメッセージ出力をまとめる。
package logx

import (
	"fmt"
	"os"
)

// Fatalf はメッセージを出して終了コード 1 で終了する。
func Fatalf(format string, a ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
	os.Exit(1)
}

// Errorf はメッセージを出して処理を続ける。
func Errorf(format string, a ...any) { fmt.Fprintf(os.Stderr, format+"\n", a...) }
