//go:build !darwin

package document

import (
	"context"
	"errors"
	"os"
)

func (p *Processor) extract(context.Context, *os.File) (Output, error) {
	return Output{}, ErrUnsupported
}

func (p *Processor) render(context.Context, *os.File, int) ([]byte, int, error) {
	return nil, 0, ErrUnsupported
}

func (p *Processor) workbook(context.Context, *os.File, string) ([]Worksheet, error) {
	return nil, errors.New("当前平台没有 Excel 预览器")
}
