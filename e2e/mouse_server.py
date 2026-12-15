import json
import os
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

from harness import artifact

capture_lock = threading.Lock()


def panel(panel_id, panel_type, title, y, expression):
    return {
        "id": panel_id, "type": panel_type, "title": title,
        "datasource": {"uid": "${datasource}", "type": "prometheus"},
        "targets": [{
            "refId": "A", "expr": expression, "instant": False, "range": True,
            "datasource": {"uid": "${datasource}", "type": "prometheus"},
        }],
        "gridPos": {"x": 0, "y": y, "w": 24, "h": 8 if panel_id != 101 else 4},
        "fieldConfig": {"defaults": {}, "overrides": []},
    }


VARIABLES = [
    {"name": "datasource", "type": "datasource", "query": "prometheus",
     "current": {"text": "Prometheus", "value": "prom1"}},
    {"name": "region", "type": "custom", "query": "alpha,beta",
     "current": {"text": "alpha", "value": "alpha"}},
]
OVERVIEW = {
    "title": "Service Overview", "refresh": False,
    "time": {"from": "now-6h", "to": "now"},
    "templating": {"list": VARIABLES},
    "panels": [
        panel(101, "stat", "Summary", 0, "overview_summary"),
        panel(102, "timeseries", "Regional request rate", 4, 'request_rate{region="$region"}'),
        panel(103, "stat", "Trailing panel", 12, "overview_trailing"),
        panel(104, "stat", "Bottom panel", 20, "overview_bottom"),
    ],
}
LINK_PANEL = panel(201, "stat", "$region", 40, "region_summary")
LINK_PANEL["fieldConfig"]["defaults"]["links"] = [{
    "title": "Region: ${__field.labels.region}",
    "url": "/d/region-detail?var-region=${__field.labels.region}&from=1700001000000&to=1700004600000",
}]
OVERVIEW["panels"].append({
    "id": 200, "type": "row", "title": "Collapsed", "collapsed": True,
    "panels": [LINK_PANEL], "gridPos": {"x": 0, "y": 40, "w": 24, "h": 1},
})
REGION = {
    "title": "Region Details", "refresh": False,
    "time": {"from": "now-1h", "to": "now"},
    "templating": {"list": VARIABLES},
    "panels": [panel(301, "timeseries", "Region detail: $region", 0, 'region_detail{region="$region"}')],
}


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        parsed = self.path.split("?", 1)[0]
        if parsed == "/api/dashboards/uid/overview":
            self.send_json({"dashboard": OVERVIEW})
        elif parsed == "/api/dashboards/uid/region-detail":
            self.send_json({"dashboard": REGION})
        elif parsed == "/api/datasources":
            self.send_json([{"uid": "prom1", "name": "Prometheus", "type": "prometheus"}])
        elif parsed.startswith("/api/search"):
            self.send_json([{"uid": "overview", "title": OVERVIEW["title"], "type": "dash-db"}])
        else:
            self.send_error(404)

    def do_POST(self):
        if self.path != "/api/ds/query":
            self.send_error(404)
            return
        payload = json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))))
        capture_path = self.server.capture_path
        with capture_lock, capture_path.open("a") as capture:
            for query in payload["queries"]:
                capture.write(json.dumps({
                    "from": payload["from"], "to": payload["to"],
                    "expr": query["expr"], "datasource": query["datasource"]["uid"],
                }) + "\n")
        results = {}
        for query in payload["queries"]:
            ref = query["refId"]
            results[ref] = {"frames": [{
                "schema": {"refId": ref, "fields": [
                    {"name": "Time", "type": "time"},
                    {"name": "Value", "type": "number"},
                ]},
                "data": {"values": [[1700000000000, 1700000060000], [2, 3]]},
            }]}
        self.send_json({"results": results})

    def send_json(self, value):
        body = json.dumps(value).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *_):
        pass


if __name__ == "__main__":
    port = int(os.environ.get("G5A_MOUSE_PORT", "18089"))
    server = ThreadingHTTPServer(("127.0.0.1", port), Handler)
    server.capture_path = artifact(os.environ.get("G5A_MOUSE_CAPTURE", "mouse-queries.json"))
    server.capture_path.write_text("")
    server.serve_forever()
