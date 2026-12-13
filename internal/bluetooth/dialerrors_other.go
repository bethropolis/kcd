//go:build !darwin

package bluetooth

// classifyDialError keeps the pre-existing retry-with-backoff behaviour off
// macOS: the platform backends there surface no typed dial classes.
func classifyDialError(error) DialAction {
	return DialActionRetryTransient
}
