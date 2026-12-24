export class FakeXMLHttpRequest {
  static last: FakeXMLHttpRequest | null = null;

  method = "";
  url = "";
  async = false;
  headers: Record<string, string> = {};
  body: unknown = null;
  status = 0;
  statusText = "";
  responseText = "";
  responseHeaders = "content-type: application/json\r\n";
  timeout = 0;
  upload: {
    onprogress?: (event: ProgressEvent) => void;
    onload?: () => void;
  } = {};
  onload: (() => void) | null = null;
  onerror: (() => void) | null = null;

  constructor() {
    FakeXMLHttpRequest.last = this;
  }

  open(method: string, url: string, async = true) {
    this.method = method;
    this.url = url;
    this.async = async;
  }

  setRequestHeader(key: string, value: string) {
    this.headers[key] = value;
  }

  getAllResponseHeaders() {
    return this.responseHeaders;
  }

  send(body: unknown) {
    this.body = body;
  }

  emitProgress(loaded: number, total: number) {
    this.upload.onprogress?.({ lengthComputable: true, loaded, total } as ProgressEvent);
  }

  emitUploadComplete() {
    this.upload.onload?.();
  }

  respond(status: number, body = "") {
    this.status = status;
    this.statusText = status >= 400 ? "Error" : "OK";
    this.responseText = body;
    this.onload?.();
  }
}
