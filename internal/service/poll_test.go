package service

import (
	"context"
	"errors"
	"testing"

	"guntacontrol/internal/boiler"
)

type fakeSource struct{ err error }

func (f *fakeSource) Poll(context.Context) ([]boiler.Value, error) {
	if f.err != nil {
		return nil, f.err
	}
	return []boiler.Value{{Name: "x", Value: 1.0}}, nil
}

func TestPollerKeepsLastOKAcrossErrors(t *testing.T) {
	src := &fakeSource{}
	p := NewPoller(src, 0)

	p.pollOnce(context.Background())
	ok := p.Snapshot().LastOK
	if ok.IsZero() {
		t.Fatal("LastOK not set after a successful poll")
	}

	src.err = errors.New("boom")
	p.pollOnce(context.Background())
	s := p.Snapshot()
	if s.Err == "" || !s.LastOK.Equal(ok) {
		t.Fatalf("after failed poll: err=%q LastOK=%v, want error and LastOK=%v", s.Err, s.LastOK, ok)
	}
}
