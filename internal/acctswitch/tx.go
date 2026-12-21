package acctswitch

import "fmt"

// ApplyTransaction executes writeAndVerify and, on any error, invokes restore.
// If restore also fails, it returns ErrRollbackFailed so callers never mistake
// a broken rollback for a clean failure.
func ApplyTransaction(writeAndVerify func() error, restore func() error) error {
	err := writeAndVerify()
	if err == nil {
		return nil
	}
	if rerr := restore(); rerr != nil {
		return fmt.Errorf("%w: write error (%v), restore error (%v)", ErrRollbackFailed, err, rerr)
	}
	return err
}
