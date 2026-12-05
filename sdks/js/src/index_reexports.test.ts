/**
 * Function coverage for the top-level re-export bindings of index.ts:
 * ts-jest's CommonJS output compiles each named re-export into a getter;
 * the instrumentation counter only increments when the test side really imports and reads the binding.
 * This file consumes the re-export surface one by one from the public entry (src/index)
 * and asserts the basic createClient contract, guarding against silent drift of that surface.
 */
import {
  createClient,
  TCPTransport,
  traceParentFromContext,
  traceIdFromContext,
  Invoker,
  createInvoker,
  InvokerError,
  InvokerEventSource,
  registerFromOpenAPI,
} from "./index";
import * as reexports from "./index";
import defaultExport from "./index";

describe("index re-export surface", () => {
  test("transport / trace / invoker / openapi re-exports 均可从入口访问", () => {
    expect(typeof TCPTransport).toBe("function");
    expect(typeof traceParentFromContext).toBe("function");
    expect(typeof traceIdFromContext).toBe("function");
    expect(typeof Invoker).toBe("function");
    expect(typeof createInvoker).toBe("function");
    expect(typeof InvokerError).toBe("function");
    expect(typeof InvokerEventSource).toBe("function");
    expect(typeof registerFromOpenAPI).toBe("function");
  });

  test("createClient 构造默认客户端", () => {
    const client = createClient();
    expect(client).toBeDefined();
    expect(typeof client.registerFunction).toBe("function");
    expect(typeof client.connect).toBe("function");
  });

  test("star re-export（./protocol）符号经入口访问", () => {
    // the "export * from \"./protocol\"" getters count only when the binding is really read.
    expect(typeof reexports.newMessage).toBe("function");
    expect(typeof reexports.parseMessage).toBe("function");
    expect(typeof reexports.getResponseMsgId).toBe("function");
    expect(typeof reexports.MSG_INVOKE_REQUEST).toBe("number");
  });

  test("default 导出为 BasicClient 构造器", () => {
    expect(typeof defaultExport).toBe("function");
    const client = new defaultExport({});
    expect(typeof client.registerFunction).toBe("function");
  });

  test("InvokerError 形态与 re-export 一致", () => {
    const err = new InvokerError("boom", 500);
    expect(err).toBeInstanceOf(Error);
    expect(err.message).toBe("boom");
    expect(err.status).toBe(500);
  });

  test("createInvoker 构造 Invoker 实例", () => {
    const invoker = createInvoker({ baseUrl: "http://127.0.0.1:18780" });
    expect(invoker).toBeInstanceOf(Invoker);
    expect(typeof invoker.invoke).toBe("function");
  });
});
