from dataclasses import asdict, dataclass


@dataclass
class Issue:
    id: int
    title: str
    status: str = "open"

    def to_dict(self):
        return asdict(self)
