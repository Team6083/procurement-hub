package csvio

import (
	"errors"
	"strings"
	"testing"

	"github.com/shopspring/decimal"
)

func TestWrite(t *testing.T) {
	neg := decimal.RequireFromString("-1.5")
	f := File{Name: "申請 1.csv", Header: []string{"a", "b", "c", "d"}, Rows: [][]Cell{{Text("=1+1"), Text(`x, "y"`), Amount(&neg, 2), Amount(nil, 2)}}}
	got, err := f.Bytes()
	if want := "\ufeffa,b,c,d\r\n'=1+1,\"x, \"\"y\"\"\",-1.50,\r\n"; err != nil || string(got) != want {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
	if got, want := disposition(f.Name), `attachment; filename="__ 1.csv"; filename*=UTF-8''%E7%94%B3%E8%AB%8B%201.csv`; got != want {
		t.Errorf("disposition = %s, want %s", got, want)
	}
}

func TestReadNumbersRowsLikeASpreadsheet(t *testing.T) {
	header, rows, err := Read([]byte("\ufeff Name ,notes\r\n'=a,\"two\r\nlines\"\r\n\r\n,\r\nb,,extra\r\n"), 10)
	if err != nil || strings.Join(header, "|") != "name|notes" || len(rows) != 2 {
		t.Fatalf("header %v, rows %v, err %v", header, rows, err)
	}
	if rows[0].Number != 2 || rows[0].Cells["name"] != "=a" || rows[0].Extra {
		t.Errorf("first = %+v", rows[0])
	}
	if rows[1].Number != 5 || rows[1].Cells["name"] != "b" || !rows[1].Extra {
		t.Errorf("second = %+v", rows[1])
	}
	if _, _, err := Read([]byte("a\n1\n2\n"), 1); !errors.Is(err, ErrTooManyRows) {
		t.Errorf("too many rows: %v", err)
	}
	var se *SyntaxError
	if _, _, err := Read([]byte("a\n1\nx\"y\n"), 9); !errors.As(err, &se) || se.Row != 3 {
		t.Errorf("syntax error = %v", err)
	}
	if _, _, err := Read([]byte{'a', '\n', 0xff}, 9); !errors.As(err, &se) {
		t.Errorf("not UTF-8: %v", err)
	}
}
