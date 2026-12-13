def parse_qty(raw):
    return int(raw)


def build_order(payload):
    qty = parse_qty(payload.get("qty", "1"))
    if qty < 0:
        raise ValueError("negative qty")
    return {"sku": payload["sku"], "qty": qty}


def process(payload):
    if not payload.get("sku"):
        raise ValueError("missing sku")
    return build_order(payload)
