//go:build !darwin && !linux

package battery

func readLocalBattery() (int, bool, error) { return 0, false, errNoBattery }
