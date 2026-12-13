class StoreError(ValueError):
    """Raised when a store operation is invalid."""


class Store:
    def __init__(self):
        self._items = {}

    def add(self, name, qty, price):
        if qty <= 0:
            raise StoreError("qty must be positive")
        item = self._items.get(name)
        if item is None:
            item = {"qty": 0, "price": float(price)}
            self._items[name] = item
        item["qty"] += qty
        item["price"] = float(price)

    def quantity(self, name):
        item = self._items.get(name)
        return item["qty"] if item else 0
