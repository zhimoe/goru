import sys

from store import Store, StoreError


def run(commands):
    store = Store()
    output = []
    for command in commands:
        parts = command.split(":")
        action = parts[0]
        if action == "add":
            name, qty, price = parts[1], int(parts[2]), float(parts[3])
            store.add(name, qty, price)
            output.append(f"added {name} {qty}")
        elif action == "qty":
            name = parts[1]
            output.append(f"{name}={store.quantity(name)}")
        else:
            raise StoreError(f"unknown command: {action}")
    return output


def main(argv=None):
    commands = sys.argv[1:] if argv is None else argv
    print("\n".join(run(commands)))


if __name__ == "__main__":
    main()
