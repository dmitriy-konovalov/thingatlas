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
};

export class UploadNetworkError extends Error {
  constructor(message = "Network error during upload") {
    super(message);
    this.name = "UploadNetworkError";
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

  private prepareRequest(method: Method, argsHeaders?: Record<string, string>): RequestInit {
    const headers: Record<string, string> = {
      ...argsHeaders,
      ...this.headers,
    };
    const token = this.token();
    if (token !== "") {
      headers["Authorization"] = token;
    }
    return { method, headers };
  }

  private async responseResult<T>(response: Response): Promise<TResponse<T>> {
    const data = await this.readResponseData<T>(response);
    return {
      status: response.status,
      error: !response.ok,
      data,
      response,
    };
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
    // Content-Type stays unset so the browser writes the multipart boundary.
    const payload = this.prepareRequest(Method.POST, args.headers);
    const headers = payload.headers as Record<string, string>;

    const blocked = this.requestGuard?.({
      method: Method.POST,
      url: args.url,
      headers: { ...headers },
    });
    if (blocked) {
      this.callResponseInterceptors(blocked, payload);
      return this.responseResult<T>(blocked);
    }

    return new Promise<TResponse<T>>((resolve, reject) => {
      const xhr = new XMLHttpRequest();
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

      xhr.onerror = () => reject(new UploadNetworkError());
      xhr.onload = () => {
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
        this.callResponseInterceptors(response.clone(), payload);
        void this.responseResult<T>(response).then(resolve).catch(reject);
      };

      xhr.send(args.data);
    });
  }

  private methodSupportsBody(method: Method): boolean {
    return method === Method.POST || method === Method.PUT || method === Method.PATCH;
  }

  private async do<T>(method: Method, rargs: RequestArgs<unknown>): Promise<TResponse<T>> {
    const payload = this.prepareRequest(method, rargs.headers);
    const headers = payload.headers as Record<string, string>;

    if (this.methodSupportsBody(method)) {
      if (rargs.data) {
        payload.body = rargs.data;
      } else {
        headers["Content-Type"] = "application/json";
        payload.body = JSON.stringify(rargs.body);
      }
    }

    const blocked = this.requestGuard?.({
      method,
      url: rargs.url,
      headers: { ...headers },
    });
    if (blocked) {
      this.callResponseInterceptors(blocked, payload);
      return this.responseResult<T>(blocked);
    }

    const response = await fetch(this.url(rargs.url), payload);
    this.callResponseInterceptors(response, payload);
    return this.responseResult<T>(response);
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
