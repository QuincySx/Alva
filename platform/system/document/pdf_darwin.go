// INPUT: A pinned read-only PDF descriptor, fixed Apple PDFKit/JXA program and owned-process memory observations.
// OUTPUT: At most 512 pages/2 MiB UTF-8 text under timeout, output and observed-memory watchdogs.
// POS: [platform / OS primitive] Isolates PDFKit native allocations and joins actual child/readers before releasing ownership.
//go:build darwin

package document

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/platform/system/process"
)

// Apple documents per-page text, page-count and lock state separately:
// https://developer.apple.com/documentation/pdfkit/pdfpage/string
// https://developer.apple.com/documentation/pdfkit/pdfdocument/pagecount
// The fixed program uses JavaScriptObjC only, with no Application/AppleEvents,
// eval, document actions, user libraries or document-provided program source.
// No source path is interpolated: fd 3 is the explicitly granted read-only file.
const pdfProgram = `ObjC.import('/System/Library/Frameworks/Foundation.framework');
ObjC.import('/System/Library/Frameworks/PDFKit.framework');
function run(argv) {
  const doc = $.PDFDocument.alloc.initWithURL($.NSURL.fileURLWithPath('/dev/fd/3'));
  if (!doc || doc.isNil() || doc.isLocked) throw Error('ALVA_PDF_INVALID');
  const pages = Number(doc.pageCount);
  if (pages < 1) throw Error('ALVA_PDF_INVALID');
  if (pages > 512) throw Error('ALVA_PDF_PAGES');
  let bytes = 0;
  let texts = [];
  for (let i = 0; i < pages; i++) {
    const page = doc.pageAtIndex(i);
    const text = page.string;
    if (text && !text.isNil()) {
      const size = Number(text.lengthOfBytesUsingEncoding($.NSUTF8StringEncoding));
      if (bytes + size + 1 > 2097152) throw Error('ALVA_PDF_TEXT');
      bytes += size + 1;
      texts.push(ObjC.unwrap(text));
    } else {
      bytes += 1;
      texts.push('');
    }
  }
  const body = texts.join('\n');
  if (body.trim().length === 0) throw Error('ALVA_PDF_INVALID');
  const stdout = $.NSFileHandle.fileHandleWithStandardOutput;
  stdout.writeData($(JSON.stringify({pages: pages}) + '\n').dataUsingEncoding($.NSUTF8StringEncoding));
  stdout.writeData($(body).dataUsingEncoding($.NSUTF8StringEncoding));
}`

type pdfCaptured struct {
	data   []byte
	err    error
	stdout bool
}

func (p *Processor) extract(ctx context.Context, source *os.File) (Output, error) {
	body, pages, err := p.runPDF(ctx, source, []string{"-l", "JavaScript", "-e", pdfProgram}, MaxTextBytes, MaxPages)
	if err != nil {
		return Output{}, err
	}
	if !utf8.Valid(body) || strings.TrimSpace(string(body)) == "" {
		return Output{}, ErrInvalidPDF
	}
	return Output{Text: string(body), Pages: pages, Processor: "macOS PDFKit via isolated fixed JavaScriptObjC worker"}, nil
}

const rasterProgram = `ObjC.import('PDFKit'); ObjC.import('AppKit');
function run(argv) {
 const doc = $.PDFDocument.alloc.initWithURL($.NSURL.fileURLWithPath('/dev/fd/3'));
 if (!doc || doc.isNil() || doc.isLocked) throw Error('invalid PDF');
 const pages = Number(doc.pageCount), n = Number(argv[0]);
 if (n < 1 || n > pages) throw Error('invalid page');
 const page = doc.pageAtIndex(n-1);
 const img = page.thumbnailOfSizeForBox($.NSMakeSize(1600,1600), 1);
 const rep = $.NSBitmapImageRep.imageRepWithData(img.TIFFRepresentation);
 const png = rep.representationUsingTypeProperties($.NSBitmapImageFileTypePNG, $({}));
 if (!png || png.isNil()) throw Error('invalid page bitmap');
 const out = $.NSFileHandle.fileHandleWithStandardOutput;
 out.writeData($(JSON.stringify({pages:pages})+'\n').dataUsingEncoding($.NSUTF8StringEncoding));
 out.writeData(png);
}`

func (p *Processor) render(ctx context.Context, source *os.File, page int) ([]byte, int, error) {
	return p.runPDF(ctx, source, []string{"-l", "JavaScript", "-e", rasterProgram, strconv.Itoa(page)}, 16<<20, 1<<30)
}

func (p *Processor) runPDF(ctx context.Context, source *os.File, args []string, limit, maxPages int) ([]byte, int, error) {
	stdout, stderr, err := p.runDocumentWorker(ctx, process.Config{Command: "/usr/bin/osascript", Args: args, Cwd: "/", ReadFiles: []*os.File{source}}, limit+4096)
	if err != nil {
		switch {
		case bytes.Contains(stderr, []byte("ALVA_PDF_PAGES")):
			err = errors.Join(err, ErrPageLimit)
		case bytes.Contains(stderr, []byte("ALVA_PDF_TEXT")):
			err = errors.Join(err, ErrOutputLimit)
		default:
			err = errors.Join(err, ErrInvalidPDF)
		}
		return nil, 0, err
	}
	newline := bytes.IndexByte(stdout, '\n')
	if newline < 0 || newline > 4096 {
		return nil, 0, ErrInvalidPDF
	}
	var header struct {
		Pages int `json:"pages"`
	}
	if json.Unmarshal(stdout[:newline], &header) != nil || header.Pages < 1 || header.Pages > maxPages {
		return nil, 0, ErrInvalidPDF
	}
	body := stdout[newline+1:]
	if len(body) > limit {
		return nil, 0, ErrOutputLimit
	}
	return body, header.Pages, nil
}

func (p *Processor) runDocumentWorker(ctx context.Context, config process.Config, limit int) ([]byte, []byte, error) {
	child, err := p.start(ctx, config)
	if err != nil {
		return nil, nil, err
	}
	_ = child.Stdin.Close()
	captured := make(chan pdfCaptured, 2)
	read := func(stream io.Reader, stdout bool, limit int) {
		data, err := io.ReadAll(io.LimitReader(stream, int64(limit)+1))
		if len(data) > limit {
			data = data[:limit]
			if stdout {
				err = errors.Join(err, ErrOutputLimit)
			} else {
				err = errors.Join(err, errors.New("Document decoder diagnostics exceeded 16 KiB"))
			}
		}
		captured <- pdfCaptured{data, err, stdout}
	}
	go read(child.Stdout, true, limit)
	go read(child.Stderr, false, 16<<10)
	ticker := time.NewTicker(memoryInterval)
	defer ticker.Stop()
	remaining := 2
	var stdout, stderr []byte
	var runErr error
	closing := false
	closeChild := func() {
		if !closing {
			closing = true
			child.BeginClose()
		}
	}
	waitResult := make(chan error, 1)
	waiting, waited := false, false
	ctxDone := ctx.Done()
	for remaining > 0 || !waited {
		if remaining == 0 && !waiting {
			waiting = true
			go func() { waitResult <- child.Wait(ctx) }()
		}
		select {
		case result := <-captured:
			remaining--
			if result.stdout {
				stdout = result.data
			} else {
				stderr = result.data
			}
			if result.err != nil && !(closing && errors.Is(result.err, os.ErrClosed)) {
				runErr = errors.Join(runErr, result.err)
				closeChild()
			}
		case err := <-waitResult:
			runErr = errors.Join(runErr, err)
			waited = true
		case <-ticker.C:
			memory, err := child.MemoryBytes()
			if err != nil && !errors.Is(err, os.ErrClosed) {
				runErr = errors.Join(runErr, errors.New("Document decoder memory inspection unavailable; processing stopped"))
				closeChild()
			} else if memory > p.memoryLimit {
				runErr = errors.Join(runErr, ErrMemoryLimit)
				closeChild()
			}
		case <-ctxDone:
			runErr = errors.Join(runErr, ctx.Err())
			ctxDone = nil
			closeChild()
		}
	}
	cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	runErr = errors.Join(runErr, child.Close(cleanup))
	p.release(child)
	code, ended := child.ExitCode()
	if !ended || code != 0 || !child.CleanupComplete() {
		runErr = errors.Join(runErr, errors.New("文档解码进程未正常结束"))
	}
	return stdout, stderr, runErr
}
