def transform(records, mode):
    rows = [str(record).strip() for record in records if record is not None]
    if mode == "slow":
        rows = sorted(rows, reverse=True)
    return "\n".join(rows)
