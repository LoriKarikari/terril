import sys

from flask import Flask

server = Flask(__name__)


@server.get("/")
def index():
    return f"hello from python {sys.version_info.major}.{sys.version_info.minor}"
