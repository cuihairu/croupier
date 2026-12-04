package io.github.cuihairu.croupier.sdk.wire;

import com.google.protobuf.CodedInputStream;
import com.google.protobuf.CodedOutputStream;
import com.google.protobuf.WireFormat;
import io.github.cuihairu.croupier.sdk.SdkInfo;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.Arrays;
import java.util.LinkedHashMap;
import java.util.Map;

/**
 * Minimal protobuf encoders/decoders for SDK wire messages.
 */
public final class SdkWireMessages {
    private SdkWireMessages() {
    }

    public static byte[] encodeInvokeRequest(InvokeRequest message) {
        return encode(out -> {
            writeString(out, 1, message.functionId);
            writeString(out, 2, message.idempotencyKey);
            writeBytes(out, 3, message.payload);
            for (Map.Entry<String, String> entry : message.metadata.entrySet()) {
                writeMessage(out, 4, encodeMapEntry(entry.getKey(), entry.getValue()));
            }
        });
    }

    public static InvokeRequest decodeInvokeRequest(byte[] data) {
        String functionId = "";
        String idempotencyKey = "";
        byte[] payload = new byte[0];
        Map<String, String> metadata = new LinkedHashMap<>();
        CodedInputStream input = newInput(data);
        try {
            while (!input.isAtEnd()) {
                int tag = input.readTag();
                if (tag == 0) {
                    break;
                }
                switch (WireFormat.getTagFieldNumber(tag)) {
                    case 1 -> functionId = input.readString();
                    case 2 -> idempotencyKey = input.readString();
                    case 3 -> payload = input.readByteArray();
                    case 4 -> readMapEntry(input.readByteArray(), metadata);
                    default -> input.skipField(tag);
                }
            }
        } catch (IOException e) {
            throw new IllegalArgumentException("Failed to decode InvokeRequest", e);
        }
        return new InvokeRequest(functionId, idempotencyKey, payload, metadata);
    }

    public static byte[] encodeInvokeResponse(InvokeResponse message) {
        return encode(out -> writeBytes(out, 1, message.payload));
    }

    public static InvokeResponse decodeInvokeResponse(byte[] data) {
        byte[] payload = new byte[0];
        CodedInputStream input = newInput(data);
        try {
            while (!input.isAtEnd()) {
                int tag = input.readTag();
                if (tag == 0) {
                    break;
                }
                if (WireFormat.getTagFieldNumber(tag) == 1) {
                    payload = input.readByteArray();
                } else {
                    input.skipField(tag);
                }
            }
        } catch (IOException e) {
            throw new IllegalArgumentException("Failed to decode InvokeResponse", e);
        }
        return new InvokeResponse(payload);
    }

    public static byte[] encodeStartTaskResponse(StartTaskResponse message) {
        return encode(out -> writeString(out, 1, message.taskId));
    }

    public static StartTaskResponse decodeStartTaskResponse(byte[] data) {
        String taskId = "";
        CodedInputStream input = newInput(data);
        try {
            while (!input.isAtEnd()) {
                int tag = input.readTag();
                if (tag == 0) {
                    break;
                }
                if (WireFormat.getTagFieldNumber(tag) == 1) {
                    taskId = input.readString();
                } else {
                    input.skipField(tag);
                }
            }
        } catch (IOException e) {
            throw new IllegalArgumentException("Failed to decode StartTaskResponse", e);
        }
        return new StartTaskResponse(taskId);
    }

    public static byte[] encodeTaskStreamRequest(TaskStreamRequest message) {
        return encode(out -> writeString(out, 1, message.taskId));
    }

    public static TaskStreamRequest decodeTaskStreamRequest(byte[] data) {
        String taskId = "";
        CodedInputStream input = newInput(data);
        try {
            while (!input.isAtEnd()) {
                int tag = input.readTag();
                if (tag == 0) {
                    break;
                }
                if (WireFormat.getTagFieldNumber(tag) == 1) {
                    taskId = input.readString();
                } else {
                    input.skipField(tag);
                }
            }
        } catch (IOException e) {
            throw new IllegalArgumentException("Failed to decode TaskStreamRequest", e);
        }
        return new TaskStreamRequest(taskId);
    }

    public static byte[] encodeTaskEvent(TaskEvent message) {
        return encode(out -> {
            writeString(out, 1, message.type);
            writeString(out, 2, message.message);
            writeInt32(out, 3, message.progress);
            writeBytes(out, 4, message.payload);
        });
    }

    public static TaskEvent decodeTaskEvent(byte[] data) {
        String type = "";
        String message = "";
        int progress = 0;
        byte[] payload = new byte[0];
        CodedInputStream input = newInput(data);
        try {
            while (!input.isAtEnd()) {
                int tag = input.readTag();
                if (tag == 0) {
                    break;
                }
                switch (WireFormat.getTagFieldNumber(tag)) {
                    case 1 -> type = input.readString();
                    case 2 -> message = input.readString();
                    case 3 -> progress = input.readInt32();
                    case 4 -> payload = input.readByteArray();
                    default -> input.skipField(tag);
                }
            }
        } catch (IOException e) {
            throw new IllegalArgumentException("Failed to decode TaskEvent", e);
        }
        return new TaskEvent(type, message, progress, payload);
    }

    public static byte[] encodeCancelTaskRequest(CancelTaskRequest message) {
        return encode(out -> writeString(out, 1, message.taskId));
    }

    public static CancelTaskRequest decodeCancelTaskRequest(byte[] data) {
        String taskId = "";
        CodedInputStream input = newInput(data);
        try {
            while (!input.isAtEnd()) {
                int tag = input.readTag();
                if (tag == 0) {
                    break;
                }
                if (WireFormat.getTagFieldNumber(tag) == 1) {
                    taskId = input.readString();
                } else {
                    input.skipField(tag);
                }
            }
        } catch (IOException e) {
            throw new IllegalArgumentException("Failed to decode CancelTaskRequest", e);
        }
        return new CancelTaskRequest(taskId);
    }

    public static byte[] encodeProviderConnectRequest(ProviderConnectRequest message) {
        return encode(out -> {
            writeString(out, 1, message.serviceId);
            writeString(out, 2, message.version);
            for (ProviderFunctionDescriptor function : message.functions) {
                writeMessage(out, 3, encodeProviderFunctionDescriptor(function));
            }
            writeString(out, 4, message.sdkLanguage);
            writeString(out, 5, message.sdkVersion);
            writeString(out, 6, message.sdkName);
            writeString(out, 7, message.protocolVersion);
            for (Map.Entry<String, String> entry : message.metadata.entrySet()) {
                writeMessage(out, 13, encodeMapEntry(entry.getKey(), entry.getValue()));
            }
        });
    }

    public static ProviderConnectRequest decodeProviderConnectRequest(byte[] data) {
        String serviceId = "";
        String version = "";
        java.util.List<ProviderFunctionDescriptor> functions = new java.util.ArrayList<>();
        String sdkLanguage = "";
        String sdkVersion = "";
        String sdkName = "";
        String protocolVersion = "";
        Map<String, String> metadata = new LinkedHashMap<>();
        CodedInputStream input = newInput(data);
        try {
            while (!input.isAtEnd()) {
                int tag = input.readTag();
                if (tag == 0) {
                    break;
                }
                switch (WireFormat.getTagFieldNumber(tag)) {
                    case 1 -> serviceId = input.readString();
                    case 2 -> version = input.readString();
                    case 3 -> functions.add(decodeProviderFunctionDescriptor(input.readByteArray()));
                    case 4 -> sdkLanguage = input.readString();
                    case 5 -> sdkVersion = input.readString();
                    case 6 -> sdkName = input.readString();
                    case 7 -> protocolVersion = input.readString();
                    case 13 -> readMapEntry(input.readByteArray(), metadata);
                    default -> input.skipField(tag);
                }
            }
        } catch (IOException e) {
            throw new IllegalArgumentException("Failed to decode ProviderConnectRequest", e);
        }
        return new ProviderConnectRequest(serviceId, version, "", functions, sdkLanguage, sdkVersion, sdkName, protocolVersion, metadata);
    }

    public static byte[] encodeProviderConnectResponse(ProviderConnectResponse message) {
        return encode(out -> writeString(out, 1, message.sessionId));
    }

    public static ProviderConnectResponse decodeProviderConnectResponse(byte[] data) {
        String sessionId = "";
        CodedInputStream input = newInput(data);
        try {
            while (!input.isAtEnd()) {
                int tag = input.readTag();
                if (tag == 0) {
                    break;
                }
                if (WireFormat.getTagFieldNumber(tag) == 1) {
                    sessionId = input.readString();
                } else {
                    input.skipField(tag);
                }
            }
        } catch (IOException e) {
            throw new IllegalArgumentException("Failed to decode ProviderConnectResponse", e);
        }
        return new ProviderConnectResponse(sessionId);
    }

    public static byte[] encodeHeartbeatRequest(HeartbeatRequest message) {
        return encode(out -> {
            writeString(out, 1, message.serviceId);
            writeString(out, 2, message.sessionId);
        });
    }

    public static HeartbeatRequest decodeHeartbeatRequest(byte[] data) {
        String serviceId = "";
        String sessionId = "";
        CodedInputStream input = newInput(data);
        try {
            while (!input.isAtEnd()) {
                int tag = input.readTag();
                if (tag == 0) {
                    break;
                }
                switch (WireFormat.getTagFieldNumber(tag)) {
                    case 1 -> serviceId = input.readString();
                    case 2 -> sessionId = input.readString();
                    default -> input.skipField(tag);
                }
            }
        } catch (IOException e) {
            throw new IllegalArgumentException("Failed to decode HeartbeatRequest", e);
        }
        return new HeartbeatRequest(serviceId, sessionId);
    }

    private static byte[] encode(Encoder encoder) {
        try {
            ByteArrayOutputStream output = new ByteArrayOutputStream();
            CodedOutputStream codedOutput = CodedOutputStream.newInstance(output);
            encoder.writeTo(codedOutput);
            codedOutput.flush();
            return output.toByteArray();
        } catch (IOException e) {
            throw new IllegalStateException("Failed to encode protobuf message", e);
        }
    }

    private static CodedInputStream newInput(byte[] data) {
        return CodedInputStream.newInstance(data == null ? new byte[0] : data);
    }

    private static void writeString(CodedOutputStream out, int fieldNumber, String value) throws IOException {
        if (value != null && !value.isEmpty()) {
            out.writeString(fieldNumber, value);
        }
    }

    private static void writeBytes(CodedOutputStream out, int fieldNumber, byte[] value) throws IOException {
        if (value != null && value.length > 0) {
            out.writeByteArray(fieldNumber, value);
        }
    }

    private static void writeInt32(CodedOutputStream out, int fieldNumber, int value) throws IOException {
        if (value != 0) {
            out.writeInt32(fieldNumber, value);
        }
    }

    private static void writeBool(CodedOutputStream out, int fieldNumber, boolean value) throws IOException {
        if (value) {
            out.writeBool(fieldNumber, true);
        }
    }

    private static void writeMessage(CodedOutputStream out, int fieldNumber, byte[] value) throws IOException {
        if (value != null && value.length > 0) {
            out.writeByteArray(fieldNumber, value);
        }
    }

    private static byte[] encodeMapEntry(String key, String value) {
        return encode(out -> {
            writeString(out, 1, key);
            writeString(out, 2, value);
        });
    }

    private static byte[] encodeProviderFunctionDescriptor(ProviderFunctionDescriptor message) {
        return encode(out -> {
            writeString(out, 1, message.id);
            writeString(out, 2, message.version);
            for (String tag : message.tags) {
                writeString(out, 3, tag);
            }
            writeString(out, 4, message.summary);
            writeString(out, 5, message.description);
            writeString(out, 6, message.operationId);
            writeBool(out, 7, message.deprecated);
            writeString(out, 8, message.inputSchema);
            writeString(out, 9, message.outputSchema);
            writeString(out, 10, message.resource);
            writeString(out, 11, message.operation);
            writeString(out, 12, message.risk);
            writeBool(out, 13, message.enabled);
            writeString(out, 14, message.permission);
            writeString(out, 15, message.capability);
            writeString(out, 16, message.execution);
            writeBool(out, 17, message.approvalRequired);
            writeString(out, 18, message.approvalPolicyKey);
        });
    }

    private static ProviderFunctionDescriptor decodeProviderFunctionDescriptor(byte[] data) {
        String id = "";
        String version = "";
        java.util.List<String> tags = new java.util.ArrayList<>();
        String summary = "";
        String description = "";
        String operationId = "";
        boolean deprecated = false;
        String inputSchema = "";
        String outputSchema = "";
        String resource = "";
        String operation = "";
        String risk = "";
        boolean enabled = false;
        String permission = "";
        String capability = "";
        String execution = "";
        boolean approvalRequired = false;
        String approvalPolicyKey = "";
        CodedInputStream input = newInput(data);
        try {
            while (!input.isAtEnd()) {
                int tag = input.readTag();
                if (tag == 0) {
                    break;
                }
                switch (WireFormat.getTagFieldNumber(tag)) {
                    case 1 -> id = input.readString();
                    case 2 -> version = input.readString();
                    case 3 -> tags.add(input.readString());
                    case 4 -> summary = input.readString();
                    case 5 -> description = input.readString();
                    case 6 -> operationId = input.readString();
                    case 7 -> deprecated = input.readBool();
                    case 8 -> inputSchema = input.readString();
                    case 9 -> outputSchema = input.readString();
                    case 10 -> resource = input.readString();
                    case 11 -> operation = input.readString();
                    case 12 -> risk = input.readString();
                    case 13 -> enabled = input.readBool();
                    case 14 -> permission = input.readString();
                    case 15 -> capability = input.readString();
                    case 16 -> execution = input.readString();
                    case 17 -> approvalRequired = input.readBool();
                    case 18 -> approvalPolicyKey = input.readString();
                    default -> input.skipField(tag);
                }
            }
        } catch (IOException e) {
            throw new IllegalArgumentException("Failed to decode ProviderFunctionDescriptor", e);
        }
        return new ProviderFunctionDescriptor(
            id,
            version,
            tags,
            summary,
            description,
            operationId,
            deprecated,
            inputSchema,
            outputSchema,
            resource,
            operation,
            capability,
            execution,
            approvalRequired,
            approvalPolicyKey,
            risk,
            enabled,
            permission
        );
    }

    private static void readMapEntry(byte[] data, Map<String, String> target) {
        String key = "";
        String value = "";
        CodedInputStream input = newInput(data);
        try {
            while (!input.isAtEnd()) {
                int tag = input.readTag();
                if (tag == 0) {
                    break;
                }
                switch (WireFormat.getTagFieldNumber(tag)) {
                    case 1 -> key = input.readString();
                    case 2 -> value = input.readString();
                    default -> input.skipField(tag);
                }
            }
        } catch (IOException e) {
            throw new IllegalArgumentException("Failed to decode metadata entry", e);
        }
        if (!key.isEmpty()) {
            target.put(key, value);
        }
    }

    private static byte[] copy(byte[] value) {
        return value == null ? new byte[0] : Arrays.copyOf(value, value.length);
    }

    @FunctionalInterface
    private interface Encoder {
        void writeTo(CodedOutputStream out) throws IOException;
    }

    /** ProviderDrainRequest: the Agent asks the Provider to shut down gracefully. */
    // ===== F: control-plane capability list upload =====

    public static final class ProviderMeta {
        public final String id;
        public final String version;
        public final String lang;
        public final String sdk;

        public ProviderMeta(String id, String version, String lang, String sdk) {
            this.id = id == null ? "" : id;
            this.version = version == null ? "" : version;
            this.lang = lang == null ? "" : lang;
            this.sdk = sdk == null ? "" : sdk;
        }
    }

    public static final class RegisterCapabilitiesRequest {
        public final ProviderMeta provider;
        public final byte[] manifestJsonGz;

        public RegisterCapabilitiesRequest(ProviderMeta provider, byte[] manifestJsonGz) {
            this.provider = provider;
            this.manifestJsonGz = manifestJsonGz == null ? new byte[0] : manifestJsonGz;
        }
    }

    public static byte[] encodeRegisterCapabilitiesRequest(RegisterCapabilitiesRequest message) {
        return encode(out -> {
            writeMessage(out, 1, encodeProviderMeta(message.provider));
            writeBytes(out, 2, message.manifestJsonGz);
        });
    }

    public static RegisterCapabilitiesRequest decodeRegisterCapabilitiesRequest(byte[] data) {
        ProviderMeta provider = new ProviderMeta("", "", "", "");
        byte[] manifestJsonGz = new byte[0];
        CodedInputStream input = newInput(data);
        try {
            while (!input.isAtEnd()) {
                int tag = input.readTag();
                if (tag == 0) {
                    break;
                }
                switch (WireFormat.getTagFieldNumber(tag)) {
                    case 1 -> {
                        byte[] nested = input.readByteArray();
                        CodedInputStream nestedInput = newInput(nested);
                        String id = "";
                        String version = "";
                        String lang = "";
                        String sdk = "";
                        while (!nestedInput.isAtEnd()) {
                            int nestedTag = nestedInput.readTag();
                            if (nestedTag == 0) {
                                break;
                            }
                            switch (WireFormat.getTagFieldNumber(nestedTag)) {
                                case 1 -> id = nestedInput.readString();
                                case 2 -> version = nestedInput.readString();
                                case 3 -> lang = nestedInput.readString();
                                case 4 -> sdk = nestedInput.readString();
                                default -> nestedInput.skipField(nestedTag);
                            }
                        }
                        provider = new ProviderMeta(id, version, lang, sdk);
                    }
                    case 2 -> manifestJsonGz = input.readByteArray();
                    default -> input.skipField(tag);
                }
            }
        } catch (java.io.IOException e) {
            throw new IllegalArgumentException("failed to decode RegisterCapabilitiesRequest", e);
        }
        return new RegisterCapabilitiesRequest(provider, manifestJsonGz);
    }

    private static byte[] encodeProviderMeta(ProviderMeta meta) {
        return encode(out -> {
            writeString(out, 1, meta.id);
            writeString(out, 2, meta.version);
            writeString(out, 3, meta.lang);
            writeString(out, 4, meta.sdk);
        });
    }

    // ===== F: file delivery primitives (the hotpatch P1 transport layer) =====

    public static final class FilePushRequest {
        public final String transferId;
        public final String fileName;
        public final String contentSha256;
        public final byte[] data;

        public FilePushRequest(String transferId, String fileName, String contentSha256, byte[] data) {
            this.transferId = transferId == null ? "" : transferId;
            this.fileName = fileName == null ? "" : fileName;
            this.contentSha256 = contentSha256 == null ? "" : contentSha256;
            this.data = data == null ? new byte[0] : data;
        }
    }

    public static final class FilePushResponse {
        public final String transferId;
        public final boolean ok;
        public final String storedPath;
        public final String error;

        public FilePushResponse(String transferId, boolean ok, String storedPath, String error) {
            this.transferId = transferId == null ? "" : transferId;
            this.ok = ok;
            this.storedPath = storedPath == null ? "" : storedPath;
            this.error = error == null ? "" : error;
        }
    }

    public static byte[] encodeFilePushRequest(FilePushRequest message) {
        return encode(out -> {
            writeString(out, 1, message.transferId);
            writeString(out, 2, message.fileName);
            writeString(out, 3, message.contentSha256);
            writeBytes(out, 4, message.data);
        });
    }

    public static FilePushRequest decodeFilePushRequest(byte[] data) {
        String transferId = "";
        String fileName = "";
        String contentSha256 = "";
        byte[] payload = new byte[0];
        CodedInputStream input = newInput(data);
        try {
            while (!input.isAtEnd()) {
                int tag = input.readTag();
                if (tag == 0) {
                    break;
                }
                switch (WireFormat.getTagFieldNumber(tag)) {
                    case 1 -> transferId = input.readString();
                    case 2 -> fileName = input.readString();
                    case 3 -> contentSha256 = input.readString();
                    case 4 -> payload = input.readByteArray();
                    default -> input.skipField(tag);
                }
            }
        } catch (java.io.IOException e) {
            throw new IllegalArgumentException("failed to decode FilePushRequest", e);
        }
        return new FilePushRequest(transferId, fileName, contentSha256, payload);
    }

    public static byte[] encodeFilePushResponse(FilePushResponse message) {
        return encode(out -> {
            writeString(out, 1, message.transferId);
            if (message.ok) {
                out.writeBool(2, true);
            }
            writeString(out, 3, message.storedPath);
            writeString(out, 4, message.error);
        });
    }

    public static FilePushResponse decodeFilePushResponse(byte[] data) {
        String transferId = "";
        boolean ok = false;
        String storedPath = "";
        String error = "";
        CodedInputStream input = newInput(data);
        try {
            while (!input.isAtEnd()) {
                int tag = input.readTag();
                if (tag == 0) {
                    break;
                }
                switch (WireFormat.getTagFieldNumber(tag)) {
                    case 1 -> transferId = input.readString();
                    case 2 -> ok = input.readBool();
                    case 3 -> storedPath = input.readString();
                    case 4 -> error = input.readString();
                    default -> input.skipField(tag);
                }
            }
        } catch (java.io.IOException e) {
            throw new IllegalArgumentException("failed to decode FilePushResponse", e);
        }
        return new FilePushResponse(transferId, ok, storedPath, error);
    }

    public static final class ProviderDrainRequest {
        public final String sessionId;
        public final String reason;
        public final int retryAfterMs;

        public ProviderDrainRequest(String sessionId, String reason, int retryAfterMs) {
            this.sessionId = sessionId == null ? "" : sessionId;
            this.reason = reason == null ? "" : reason;
            this.retryAfterMs = retryAfterMs;
        }
    }

    public static byte[] encodeProviderDrainRequest(ProviderDrainRequest message) {
        return encode(out -> {
            writeString(out, 1, message.sessionId);
            writeString(out, 2, message.reason);
            if (message.retryAfterMs > 0) {
                out.writeUInt32(3, message.retryAfterMs);
            }
        });
    }

    public static ProviderDrainRequest decodeProviderDrainRequest(byte[] data) {
        String sessionId = "";
        String reason = "";
        int retryAfterMs = 0;
        CodedInputStream input = newInput(data);
        try {
            while (!input.isAtEnd()) {
                int tag = input.readTag();
                if (tag == 0) {
                    break;
                }
                switch (WireFormat.getTagFieldNumber(tag)) {
                    case 1 -> sessionId = input.readString();
                    case 2 -> reason = input.readString();
                    case 3 -> retryAfterMs = input.readUInt32();
                    default -> input.skipField(tag);
                }
            }
        } catch (IOException e) {
            throw new IllegalArgumentException("Failed to decode ProviderDrainRequest", e);
        }
        return new ProviderDrainRequest(sessionId, reason, retryAfterMs);
    }

    /** ProviderDrainResponse: the empty-message acknowledgement frame. */
    public static byte[] encodeProviderDrainResponse() {
        return encode(out -> { });
    }

    public static final class InvokeRequest {
        public final String functionId;
        public final String idempotencyKey;
        public final byte[] payload;
        public final Map<String, String> metadata;

        public InvokeRequest(String functionId, String idempotencyKey, byte[] payload, Map<String, String> metadata) {
            this.functionId = functionId == null ? "" : functionId;
            this.idempotencyKey = idempotencyKey == null ? "" : idempotencyKey;
            this.payload = copy(payload);
            this.metadata = metadata == null ? Map.of() : Map.copyOf(metadata);
        }
    }

    public static final class InvokeResponse {
        public final byte[] payload;

        public InvokeResponse(byte[] payload) {
            this.payload = copy(payload);
        }

        public String payloadUtf8() {
            return new String(payload, StandardCharsets.UTF_8);
        }
    }

    public static final class StartTaskResponse {
        public final String taskId;

        public StartTaskResponse(String taskId) {
            this.taskId = taskId == null ? "" : taskId;
        }
    }

    public static final class TaskStreamRequest {
        public final String taskId;

        public TaskStreamRequest(String taskId) {
            this.taskId = taskId == null ? "" : taskId;
        }
    }

    public static final class TaskEvent {
        public final String type;
        public final String message;
        public final int progress;
        public final byte[] payload;

        public TaskEvent(String type, String message, int progress, byte[] payload) {
            this.type = type == null ? "" : type;
            this.message = message == null ? "" : message;
            this.progress = progress;
            this.payload = copy(payload);
        }

        public String payloadUtf8() {
            return new String(payload, StandardCharsets.UTF_8);
        }
    }

    public static final class CancelTaskRequest {
        public final String taskId;

        public CancelTaskRequest(String taskId) {
            this.taskId = taskId == null ? "" : taskId;
        }
    }

    public static final class ProviderConnectRequest {
        public final String serviceId;
        public final String version;
        public final String rpcAddr;
        public final java.util.List<ProviderFunctionDescriptor> functions;
        public final String sdkLanguage;
        public final String sdkVersion;
        public final String sdkName;
        public final String protocolVersion;
        // CR-FIX-11: handshake metadata (includes the platform-reserved key authToken -- the agent validates then discards it;
        // it never enters the session metadata). Field 13, aligned with the proto ProviderConnectRequest.metadata.
        public final Map<String, String> metadata;

        public ProviderConnectRequest(String serviceId, String version, String rpcAddr,
                                    java.util.List<ProviderFunctionDescriptor> functions) {
            this(serviceId, version, rpcAddr, functions, "java", SdkInfo.VERSION, "croupier-java-sdk", "1.0.0");
        }

        public ProviderConnectRequest(String serviceId, String version, String rpcAddr,
                                    java.util.List<ProviderFunctionDescriptor> functions,
                                    String sdkLanguage, String sdkVersion, String sdkName, String protocolVersion) {
            this(serviceId, version, rpcAddr, functions, sdkLanguage, sdkVersion, sdkName, protocolVersion, Map.of());
        }

        public ProviderConnectRequest(String serviceId, String version, String rpcAddr,
                                    java.util.List<ProviderFunctionDescriptor> functions,
                                    String sdkLanguage, String sdkVersion, String sdkName, String protocolVersion,
                                    Map<String, String> metadata) {
            this.serviceId = serviceId == null ? "" : serviceId;
            this.version = version == null ? "" : version;
            this.rpcAddr = rpcAddr == null ? "" : rpcAddr;
            this.functions = functions == null ? java.util.List.of() : java.util.List.copyOf(functions);
            this.sdkLanguage = sdkLanguage == null ? "" : sdkLanguage;
            this.sdkVersion = sdkVersion == null ? "" : sdkVersion;
            this.sdkName = sdkName == null ? "" : sdkName;
            this.protocolVersion = protocolVersion == null ? "" : protocolVersion;
            this.metadata = metadata == null ? Map.of() : Map.copyOf(metadata);
        }
    }

    public static final class ProviderConnectResponse {
        public final String sessionId;

        public ProviderConnectResponse(String sessionId) {
            this.sessionId = sessionId == null ? "" : sessionId;
        }
    }

    public static final class HeartbeatRequest {
        public final String serviceId;
        public final String sessionId;

        public HeartbeatRequest(String serviceId, String sessionId) {
            this.serviceId = serviceId == null ? "" : serviceId;
            this.sessionId = sessionId == null ? "" : sessionId;
        }
    }

    public static final class ProviderFunctionDescriptor {
        public final String id;
        public final String version;
        public final java.util.List<String> tags;
        public final String summary;
        public final String description;
        public final String operationId;
        public final boolean deprecated;
        public final String inputSchema;
        public final String outputSchema;
        public final String resource;
        public final String operation;
        public final String capability;
        public final String execution;
        public final boolean approvalRequired;
        public final String approvalPolicyKey;
        public final String risk;
        public final boolean enabled;
        public final String permission;

        public ProviderFunctionDescriptor(String id, String version, java.util.List<String> tags, String summary,
                                       String description, String operationId, boolean deprecated,
                                       String inputSchema, String outputSchema, String resource, String operation,
                                       String risk, boolean enabled, String permission) {
            this(id, version, tags, summary, description, operationId, deprecated, inputSchema, outputSchema,
                resource, operation, "", "", false, "", risk, enabled, permission);
        }

        public ProviderFunctionDescriptor(String id, String version, java.util.List<String> tags, String summary,
                                       String description, String operationId, boolean deprecated,
                                       String inputSchema, String outputSchema, String resource, String operation,
                                       String capability, String execution, boolean approvalRequired,
                                       String approvalPolicyKey, String risk, boolean enabled,
                                       String permission) {
            this.id = id == null ? "" : id;
            this.version = version == null ? "" : version;
            this.tags = tags == null ? java.util.List.of() : java.util.List.copyOf(tags);
            this.summary = summary == null ? "" : summary;
            this.description = description == null ? "" : description;
            this.operationId = operationId == null ? "" : operationId;
            this.deprecated = deprecated;
            this.inputSchema = inputSchema == null ? "" : inputSchema;
            this.outputSchema = outputSchema == null ? "" : outputSchema;
            this.resource = resource == null ? "" : resource;
            this.operation = operation == null ? "" : operation;
            this.capability = capability == null ? "" : capability;
            this.execution = execution == null ? "" : execution;
            this.approvalRequired = approvalRequired;
            this.approvalPolicyKey = approvalPolicyKey == null ? "" : approvalPolicyKey;
            this.risk = risk == null ? "" : risk;
            this.enabled = enabled;
            this.permission = permission == null ? "" : permission;
        }
    }
}
