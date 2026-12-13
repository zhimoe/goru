def price_a(amount):
    if amount < 0:
        raise ValueError("negative amount")
    return round(amount * 1.2, 2)


def price_b(amount):
    if amount < 0:
        raise ValueError("negative amount")
    return round(amount * 1.2, 2)


def price_c(amount, discount):
    if amount < 0:
        raise ValueError("negative amount")
    return round(amount * (1.2 - discount), 2)
