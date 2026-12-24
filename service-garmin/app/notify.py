"""Notifications: one message to an ntfy topic, which the Go API may not send
itself. The topic's name is the secret, so it goes in the body and not in the
address, and is never logged."""

import requests
from fastapi import APIRouter, HTTPException
from pydantic import BaseModel

router = APIRouter(prefix="/notify")


class Notification(BaseModel):
    server: str
    topic: str
    title: str
    message: str
    click: str = ""


@router.post("/send")
def send(n: Notification) -> dict[str, int]:
    message = {"topic": n.topic, "title": n.title, "message": n.message}
    if n.click:
        message["click"] = n.click
    try:
        r = requests.post(n.server, json=message, timeout=15, allow_redirects=False)
    except requests.RequestException:
        raise HTTPException(502, "ntfy is not answering") from None
    return {"status": r.status_code}
