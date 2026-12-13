package bluetooth

// classifyDialError keeps the pre-existing retry-with-backoff behaviour: a
// backend with no typed dial classes retries transiently. The macOS backend
// provides its own classifyDialError in dialerrors_darwin.go.
func classifyDialError(error) DialAction {
	return DialActionRetryTransient
}
