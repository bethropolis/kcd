package battery

var errNoBattery = &noBatteryError{}

type noBatteryError struct{}

func (e *noBatteryError) Error() string { return "no battery found" }
func (e *noBatteryError) Is(target error) bool {
	_, ok := target.(*noBatteryError)
	return ok
}
