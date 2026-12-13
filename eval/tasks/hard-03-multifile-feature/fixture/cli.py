from service import IssueService


def run(path, commands):
    service = IssueService(path)
    output = []
    for command in commands:
        action, _, value = command.partition(":")
        if action == "add":
            issue = service.add(value)
            output.append(f"added {issue.id} {issue.title}")
        elif action == "list":
            for issue in service.list():
                output.append(f"{issue.id} {issue.status} {issue.title}")
        else:
            raise ValueError(f"unknown command: {action}")
    return output
