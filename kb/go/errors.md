# Errors

An error is a value. Return it, do not panic. Wrap with %w so errors.Is and errors.As work.

    if err != nil {
        return fmt.Errorf("reading config: %w", err)
    }

errors.Is compares against a sentinel; errors.As unwraps into a target type.
