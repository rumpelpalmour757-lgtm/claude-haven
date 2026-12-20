package userblock

// The launcher only needs to know whether its own five keys are absent.
// Never use this read path to authorize a policy change or confirm a block.
// Require two complete, empty reads. Even one object, a partial read or an
// access error stops the launch.
func checkLaunchKeys(inspect func() (uint8, error)) (bool, error) {
	for i := 0; i < 2; i++ {
		mask, err := inspect()
		if err != nil {
			return false, err
		}
		if mask == complete {
			return true, nil
		}
		if mask != 0 {
			return false, incomplete(mask)
		}
	}
	return false, nil
}
