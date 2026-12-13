class CycleError(ValueError):
    """Raised when the dependency graph contains a cycle."""


def resolve(tasks):
    """Return a deterministic dependency order."""
    raise NotImplementedError("resolve is not implemented")
