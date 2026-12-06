// Package tristate combines checks whose inputs can be incomplete.
package tristate

type Value int

const (
	No Value = iota
	Yes
	Unknown
)

func And(a, b Value) Value {
	if a == No || b == No {
		return No
	}
	if a == Unknown || b == Unknown {
		return Unknown
	}
	return Yes
}

func Or(a, b Value) Value {
	if a == Yes || b == Yes {
		return Yes
	}
	if a == Unknown || b == Unknown {
		return Unknown
	}
	return No
}
