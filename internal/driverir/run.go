package driverir

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// The backend owns the connection, enforces the remaining byte and record
// budgets while receiving, and never interprets an endpoint supplied by a
// plan. Read counts the wire bytes before decoding. Decode counts all rows
// including those rejected by Decide.
type Transport interface {
	Begin(context.Context) error
	Read(ctx context.Context, cursor int64, bytesLeft int) (int, error)
	Decode(recordsLeft int) (int, error)
	Decide(ctx context.Context, cursor int64) (next int64, more bool, err error)
	Emit(context.Context) error
	Release() error
}

// A reused response offset is legal. The decision must advance the *request*
// cursor. The total deadline and budgets are shared across iterations.
func (p Program) Run(ctx context.Context, t Transport) (err error) {
	if len(p.code) == 0 || t == nil {
		return errors.New("uncompiled driver or absent transport")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.bounds.DeadlineMS)*time.Millisecond)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := t.Begin(ctx); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, t.Release()) }()
	var cursor int64
	rem := p.bounds
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if rem.Requests == 0 || rem.Bytes == 0 {
			return errors.New("read budget exhausted")
		}
		rem.Requests--
		n, err := t.Read(ctx, cursor, rem.Bytes)
		if err != nil {
			return err
		}
		if n < 0 || n > rem.Bytes {
			return errors.New("byte budget exceeded")
		}
		rem.Bytes -= n
		if err := ctx.Err(); err != nil {
			return err
		}
		records, err := t.Decode(rem.Records)
		if err != nil {
			return err
		}
		if records < 0 || records > rem.Records {
			return errors.New("record budget exceeded")
		}
		rem.Records -= records
		if err := ctx.Err(); err != nil {
			return err
		}
		next, more, err := t.Decide(ctx, cursor)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !more {
			if err := t.Emit(ctx); err != nil {
				return err
			}
			return ctx.Err()
		}
		if !p.loop || next <= cursor {
			return fmt.Errorf("advance requires progress after %d", cursor)
		}
		cursor = next
	}
}
