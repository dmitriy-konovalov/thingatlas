export enum Method {
  GET = "GET",
  POST = "POST",
  PUT = "PUT",
  DELETE = "DELETE",
  PATCH = "PATCH",
}

export type ResponseInterceptor = (r: Response, rq?: RequestInit) => void;

export type RequestGuardRequest = {
  method: string;
  url: string;
  headers: Record<string, string>;
};

/**
 * A guard may refuse a request before fetch() runs by returning a Response.
 * Returning null lets the ordinary request continue.
 */
export type RequestGuard = (request: RequestGuardRequest) => Response | null;

export interface TResponse<T> {
  status: number;
  error: boolean;
  data: T;
  response: Response;
}

export type RequestArgs<T> = {
  url: string;
  body?: T;
  data?: FormData;
  headers?: Record<string, string>;
};

export type UploadProgress = {
  loaded: number;
  total: number;
};

export type UploadRequestArgs = {
  url: string;
  data: FormData;
  headers?: Record<string, string>;
  onUploadProgress?: (progress: UploadProgress) => void;
  onUploadComplete?: () => void;
  signal?: AbortSignal;
};

export class UploadNetworkError extends Error {
  constructor(message = "Network error during upload") {
    super(message);
    this.name = "UploadNetworkError";
  }
}

export class UploadAbortError extends Error {
  constructor(message = "Upload aborted") {
    super(message);
    this.name = "UploadAbortError";
  }
}

export class Requests {
  private baseUrl: string;
  private token: () => string;
  private headers: Record<string, string> = {};
  private responseInterceptors: ResponseInterceptor[] = [];
  private requestGuard?: RequestGuard;

  addResponseInterceptor(interceptor: ResponseInterceptor) {
    this.responseInterceptors.push(interceptor);
  }

  setRequestGuard(guard: RequestGuard) {
    this.requestGuard = guard;
  }

  private callResponseInterceptors(response: Response, request?: RequestInit) {
    this.responseInterceptors.forEach(i => i(response.clone(), request));
  }

  private url(rest: string): string {
    return this.baseUrl + rest;
  }

  constructor(baseUrl: string, token: string | (() => string) = "", headers: Record<string, string> = {}) {
    this.baseUrl = baseUrl;
    this.token = typeof token === "string" ? () => token : token;
    this.headers = headers;
  }

  public get<T>(args: RequestArgs<T>): Promise<TResponse<T>> {
    return this.do<T>(Method.GET, args);
  }

  public post<T, U>(args: RequestArgs<T>): Promise<TResponse<U>> {
    return this.do<U>(Method.POST, args);
  }

  public put<T, U>(args: RequestArgs<T>): Promise<TResponse<U>> {
    return this.do<U>(Method.PUT, args);
  }

  public patch<T, U>(args: RequestArgs<T>): Promise<TResponse<U>> {
    return this.do<U>(Method.PATCH, args);
  }

  public delete<T>(args: RequestArgs<T>): Promise<TResponse<T>> {
    return this.do<T>(Method.DELETE, args);
  }

  /**
   * Upload multipart form data while reporting browser upload progress.
   * XMLHttpRequest exposes upload progress events and, with no timeout set,
   * lets large imports finish without a client-side deadline. The browser
   * streams a File/Blob body from disk instead of buffering it in JS.
   */
  public postUpload<T>(args: UploadRequestArgs): Promise<TResponse<T>> {
    const headers: Record<string, string> = {
      ...args.headers,
      ...this.headers,
    };
    const token = this.token();
    if (token !== "") {
      headers["Authorization"] = token;
    }
    // Leave Content-Type unset so the browser writes the multipart boundary.

    const blocked = this.requestGuard?.({
      method: Method.POST,
      url: args.url,
      headers: { ...headers },
    });
    if (blocked) {
      this.callResponseInterceptors(blocked, { method: Method.POST, headers });
      return this.readResponseData<T>(blocked).then(data => ({
        status: blocked.status,
        error: !blocked.ok,
        data,
        response: blocked,
      }));
    }

    return new Promise<TResponse<T>>((resolve, reject) => {
      if (args.signal?.aborted) {
        reject(new UploadAbortError());
        return;
      }

      const xhr = new XMLHttpRequest();
      const cleanup = () => {
        args.signal?.removeEventListener("abort", handleSignalAbort);
      };
      const handleSignalAbort = () => {
        xhr.abort();
      };
      const fail = (error: Error) => {
        cleanup();
        reject(error);
      };

      xhr.open(Method.POST, this.url(args.url), true);
      for (const [key, value] of Object.entries(headers)) {
        xhr.setRequestHeader(key, value);
      }

      xhr.upload.onprogress = event => {
        if (!event.lengthComputable) {
          return;
        }
        args.onUploadProgress?.({
          loaded: event.loaded,
          total: event.total,
        });
      };
      xhr.upload.onload = () => {
        args.onUploadComplete?.();
      };

      xhr.onerror = () => fail(new UploadNetworkError());
      xhr.onabort = () => fail(new UploadAbortError());
      xhr.onload = () => {
        cleanup();
        const responseHeaders = new Headers();
        for (const line of xhr
          .getAllResponseHeaders()
          .trim()
          .split(/[\r\n]+/)) {
          if (!line) {
            continue;
          }
          const separator = line.indexOf(":");
          if (separator > 0) {
            responseHeaders.append(line.slice(0, separator).trim(), line.slice(separator + 1).trim());
          }
        }
        const response = new Response(xhr.responseText || null, {
          status: xhr.status,
          statusText: xhr.statusText,
          headers: responseHeaders,
        });
        this.callResponseInterceptors(response.clone(), {
          method: Method.POST,
          headers,
        });
        void this.readResponseData<T>(response)
          .then(data => {
            resolve({
              status: xhr.status,
              error: !(xhr.status >= 200 && xhr.status < 300),
              data,
              response,
            });
          })
          .catch(reject);
      };

      args.signal?.addEventListener("abort", handleSignalAbort, { once: true });
      xhr.send(args.data);
    });
  }

  private methodSupportsBody(method: Method): boolean {
    return method === Method.POST || method === Method.PUT || method === Method.PATCH;
  }

  private async do<T>(method: Method, rargs: RequestArgs<unknown>): Promise<TResponse<T>> {
    const payload: RequestInit = {
      method,
      headers: {
        ...rargs.headers,
        ...this.headers,
      } as Record<string, string>,
    };

    const token = this.token();
    if (token !== "" && payload.headers !== undefined) {
      // @ts-expect-error - we know that the header is there
      payload.headers["Authorization"] = token;
    }

    if (this.methodSupportsBody(method)) {
      if (rargs.data) {
        payload.body = rargs.data;
      } else {
        // @ts-expect-error - we know that the header is there
        payload.headers["Content-Type"] = "application/json";
        payload.body = JSON.stringify(rargs.body);
      }
    }

    const headers = payload.headers as Record<string, string>;
    const blocked = this.requestGuard?.({
      method,
      url: rargs.url,
      headers: { ...headers },
    });
    if (blocked) {
      this.callResponseInterceptors(blocked, payload);
      const blockedData = await this.readResponseData<T>(blocked);
      return {
        status: blocked.status,
        error: !blocked.ok,
        data: blockedData,
        response: blocked,
      };
    }

    const response = await fetch(this.url(rargs.url), payload);
    this.callResponseInterceptors(response, payload);

    const data = await this.readResponseData<T>(response);

    return {
      status: response.status,
      error: !response.ok,
      data,
      response,
    };
  }

  private async readResponseData<T>(response: Response): Promise<T> {
    if (response.status === 204) {
      return {} as T;
    }

    if (response.headers.get("Content-Type")?.startsWith("application/json")) {
      try {
        return await response.json();
      } catch (e) {
        return {} as T;
      }
    }

    return response.body as unknown as T;
  }
}
