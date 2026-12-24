"""Notifications: one request to a browser maker's push service, which the Go
API may not reach itself. It has checked that the address is one, and there is
nothing in the message: the browser asks the API what to show."""

import requests
from fastapi import APIRouter, HTTPException
from pydantic import BaseModel

router = APIRouter(prefix="/push")


class Push(BaseModel):
    endpoint: str
    headers: dict[str, str]


@router.post("/send")
def send(p: Push) -> dict[str, int]:
    # A redirect would leave the addresses the API checked.
    try:
        r = requests.post(p.endpoint, headers=p.headers, timeout=30, allow_redirects=False)
    except requests.RequestException as e:
        raise HTTPException(502, "the push service is not answering") from e
    return {"status": r.status_code}
