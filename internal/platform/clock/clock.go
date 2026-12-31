package clock

import "time"

type Clock interface {
	Now() time.Time
}

type Real struct{}

func (Real) Now() time.Time {
	return time.Now().UTC()
}

type Fake struct {
	Current time.Time
}

func (f *Fake) Now() time.Time {
	return f.Current.UTC()
}

func (f *Fake) Advance(d time.Duration) {
	f.Current = f.Current.Add(d)
}
