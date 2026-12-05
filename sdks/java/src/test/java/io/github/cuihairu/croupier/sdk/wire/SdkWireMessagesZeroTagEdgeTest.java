package io.github.cuihairu.croupier.sdk.wire;

import org.junit.jupiter.api.DisplayName;
import org.junit.jupiter.api.Test;

import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.lang.reflect.Proxy;

import static org.junit.jupiter.api.Assertions.*;

/**
 * SdkWireMessages edge tests: top-level unknown varint field skipField on RegisterCapabilitiesRequest,
 * IOException becoming IllegalStateException at encode time, and the behavior baseline for a
 * first byte of 0x00 (tag=0).
 *
 * Note: protobuf-java 4.29.5's CodedInputStream.readTag() throws
 * InvalidProtocolBufferException ("invalid tag (zero)") straight away for field
 * number 0 and never returns 0. The defensive `if (tag == 0) break;` branches in
 * each decoder are therefore unreachable for all input (dead code); these tests pin
 * the real behavior: truncated / zero-tag input uniformly becomes IllegalArgumentException.
 */
@DisplayName("SdkWireMessages zero-tag behavior and encode failure edge paths")
class SdkWireMessagesZeroTagEdgeTest {

    /** First byte 0x00 -> readTag throws invalid tag -> the decoder turns it into IllegalArgumentException. */
    @Test
    @DisplayName("zero leading tag fails every decoder with IllegalArgumentException")
    void zeroLeadingTagFailsEveryDecoder() {
        byte[] zeroTag = {0x00};
        assertThrows(IllegalArgumentException.class,
            () -> SdkWireMessages.decodeInvokeRequest(zeroTag));
        assertThrows(IllegalArgumentException.class,
            () -> SdkWireMessages.decodeInvokeResponse(zeroTag));
        assertThrows(IllegalArgumentException.class,
            () -> SdkWireMessages.decodeStartTaskResponse(zeroTag));
        assertThrows(IllegalArgumentException.class,
            () -> SdkWireMessages.decodeTaskStreamRequest(zeroTag));
        assertThrows(IllegalArgumentException.class,
            () -> SdkWireMessages.decodeTaskEvent(zeroTag));
        assertThrows(IllegalArgumentException.class,
            () -> SdkWireMessages.decodeCancelTaskRequest(zeroTag));
        assertThrows(IllegalArgumentException.class,
            () -> SdkWireMessages.decodeProviderConnectRequest(zeroTag));
        assertThrows(IllegalArgumentException.class,
            () -> SdkWireMessages.decodeProviderConnectResponse(zeroTag));
        assertThrows(IllegalArgumentException.class,
            () -> SdkWireMessages.decodeHeartbeatRequest(zeroTag));
        assertThrows(IllegalArgumentException.class,
            () -> SdkWireMessages.decodeRegisterCapabilitiesRequest(zeroTag));
        assertThrows(IllegalArgumentException.class,
            () -> SdkWireMessages.decodeFilePushRequest(zeroTag));
        assertThrows(IllegalArgumentException.class,
            () -> SdkWireMessages.decodeFilePushResponse(zeroTag));
        assertThrows(IllegalArgumentException.class,
            () -> SdkWireMessages.decodeProviderDrainRequest(zeroTag));
    }

    @Test
    @DisplayName("嵌套消息（map entry / FunctionDescriptor / ProviderMeta）内 tag=0 同样失败")
    void zeroTagInsideNestedMessagesFails() {
        // First byte of InvokeRequest's metadata entry (field 4) content is 0x00
        byte[] entryZero = {0x22, 0x01, 0x00};
        assertThrows(IllegalArgumentException.class,
            () -> SdkWireMessages.decodeInvokeRequest(entryZero));

        // First byte of ProviderConnectRequest's nested FunctionDescriptor (field 3) content is 0x00
        byte[] functionZero = {0x1A, 0x01, 0x00};
        assertThrows(IllegalArgumentException.class,
            () -> SdkWireMessages.decodeProviderConnectRequest(functionZero));

        // First byte of RegisterCapabilitiesRequest's nested ProviderMeta (field 1) content is 0x00
        byte[] metaZero = {0x0A, 0x01, 0x00};
        assertThrows(IllegalArgumentException.class,
            () -> SdkWireMessages.decodeRegisterCapabilitiesRequest(metaZero));
    }

    @Test
    @DisplayName("RegisterCapabilitiesRequest 顶层未知 varint 字段被 skipField")
    void registerCapabilitiesUnknownTopLevelFieldIsSkipped() {
        // field 5, wire type 0（varint）：0x28 = (5<<3)|0
        byte[] unknownVarint = {0x28, 0x01};
        SdkWireMessages.RegisterCapabilitiesRequest capabilities =
            SdkWireMessages.decodeRegisterCapabilitiesRequest(unknownVarint);
        assertEquals("", capabilities.provider.id);
        assertEquals(0, capabilities.manifestJsonGz.length);
    }

    @Test
    @DisplayName("encode 阶段 IOException 转为 IllegalStateException")
    void encodeFailureBecomesIllegalState() throws Exception {
        Class<?> encoderClass =
            Class.forName("io.github.cuihairu.croupier.sdk.wire.SdkWireMessages$Encoder");
        Object failing = Proxy.newProxyInstance(
            encoderClass.getClassLoader(),
            new Class<?>[]{encoderClass},
            (proxy, method, args) -> {
                throw new java.io.IOException("encode boom");
            });
        Method encode = SdkWireMessages.class.getDeclaredMethod("encode", encoderClass);
        encode.setAccessible(true);
        InvocationTargetException thrown = assertThrows(InvocationTargetException.class,
            () -> encode.invoke(null, failing));
        assertInstanceOf(IllegalStateException.class, thrown.getCause());
        assertEquals("Failed to encode protobuf message", thrown.getCause().getMessage());
    }
}
