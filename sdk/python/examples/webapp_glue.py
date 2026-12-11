"""Example Python business-agent web glue using GoruHTTPClient or GoruSubprocessClient.

Start Goru server first:
    goru serve --port 4096

Then run this example:
    PYTHONPATH=sdk/python python3 sdk/python/examples/webapp_glue.py
"""

from goru_sdk import GoruHTTPClient


def main() -> None:
    client = GoruHTTPClient("http://127.0.0.1:4096")
    print("Doctor:", client.doctor())
    sess = client.create_session(title="Business Agent Task")
    print("Created session:", sess["id"])
    # In your FastAPI/Flask route, trigger `client.run_turn(sid, prompt, wait=False)`
    # and forward `client.stream_events(sid)` as SSE to your frontend.


if __name__ == "__main__":
    main()
