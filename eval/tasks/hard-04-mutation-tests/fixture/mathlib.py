def add(a, b):
    return a + b


def clamp(value, low, high):
    if low > high:
        raise ValueError("low greater than high")
    if value < low:
        return low
    if value > high:
        return high
    return value


def parse_percent(text):
    text = text.strip()
    if not text.endswith("%"):
        raise ValueError("percent sign required")
    return float(text[:-1]) / 100.0
