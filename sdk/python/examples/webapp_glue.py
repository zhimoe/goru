"""Example Python business-agent web glue using MoteHTTPClient or MoteSubprocessClient.

Start Mote server first:
    mote serve --port 4096

Then run this example:
    PYTHONPATH=sdk/python python3 sdk/python/examples/webapp_glue.py
"""

from mote_sdk import MoteHTTPClient


def main() -> None:
    client = MoteHTTPClient("http://127.0.0.1:4096")
    print("Doctor:", client.doctor())
    sess = client.create_session(title="Business Agent Task")
    print("Created session:", sess["id"])
    # In your FastAPI/Flask route, trigger `client.run_turn(sid, prompt, wait=False)`
    # and forward `client.stream_events(sid)` as SSE to your frontend.


if __name__ == "__main__":
    main()
