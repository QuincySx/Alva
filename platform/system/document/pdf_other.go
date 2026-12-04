// INPUT: Explicit document requests on platforms without the validated OS PDFKit worker.
// OUTPUT: Honest unsupported result with no decoder process or fallback parser.
// POS: [platform / OS primitive] Preserves the original file and never silently acquires dependencies.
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
