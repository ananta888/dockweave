"""compare(a, b) -> -1, 0 or 1 for semantic versions (semver.org 2.0.0).

MAJOR.MINOR.PATCH with optional pre-release ("-alpha.1"); build metadata
("+build.5") is ignored. A pre-release is lower than the release; pre-release
identifiers compare numerically when both are numbers, otherwise as ASCII, and
numeric identifiers are lower than alphanumeric ones; a shorter set of
identifiers is lower when all preceding ones are equal. ValueError on invalid input.
"""


def compare(a: str, b: str) -> int:
    raise NotImplementedError
