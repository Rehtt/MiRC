// Optional companion channel for the original ESP32. The system still owns
// both HID and the headset microphone. IOBluetooth uses the main run loop.
#import <IOBluetooth/IOBluetooth.h>
#import "_cgo_export.h"

void enqueueHFP(NSData *packet);

@interface MiRCHFP : NSObject <IOBluetoothRFCOMMChannelDelegate>
@property(strong) IOBluetoothRFCOMMChannel *channel;
@property(strong) NSMutableData *buffer;
@property(strong) NSData *outgoing;
@property(strong) NSTimer *timer;
@property BOOL active;
@property BOOL legacy;
@property BOOL sentHello;
@property int waiting;
@end

@implementation MiRCHFP
- (void)disconnect {
    IOBluetoothRFCOMMChannel *channel = _channel;
    _channel = nil;
    [channel setDelegate:nil];
    [channel closeChannel];
    _buffer = nil;
    _outgoing = nil;
    if (_active) enqueueHFP(nil);
    // Older firmware closes the channel on MiRC/2. Retry once with MiRC/1.
    _legacy = _sentHello && !_active && !_legacy;
    _sentHello = NO;
    _active = NO;
}

- (void)poll {
    if (_channel) {
        if (!_active && ++_waiting >= 3) [self disconnect];
        return;
    }
    for (IOBluetoothDevice *device in [IOBluetoothDevice pairedDevices]) {
        if (![device isConnected] || ![device.name hasPrefix:@"MiRC HFP"]) continue;
        IOBluetoothRFCOMMChannel *channel = nil;
        // Channel 17 is reserved by esp32/hfp/main/receiver.c, including for
        // Macs whose cached SDP record predates the receiver service.
        IOReturn result = [device openRFCOMMChannelAsync:&channel withChannelID:17 delegate:self];
        if (result == kIOReturnSuccess) {
            _channel = channel;
            _waiting = 0;
            _buffer = [NSMutableData data];
        }
        break;
    }
}

- (void)rfcommChannelOpenComplete:(IOBluetoothRFCOMMChannel *)channel status:(IOReturn)status {
    if (channel != _channel) return;
    static char hello[][7] = {"MiRC/2", "MiRC/1"};
    if (status != kIOReturnSuccess ||
        [channel writeAsync:hello[_legacy ? 1 : 0] length:sizeof(hello[0])-1 refcon:NULL] != kIOReturnSuccess) {
        [self disconnect];
    } else {
        _sentHello = YES;
    }
}

- (void)rfcommChannelClosed:(IOBluetoothRFCOMMChannel *)channel {
    if (channel == _channel) [self disconnect];
}

- (void)rfcommChannelWriteComplete:(IOBluetoothRFCOMMChannel *)channel refcon:(void *)refcon status:(IOReturn)status {
    if (channel != _channel || !refcon) return;
    _outgoing = nil;
    if (status != kIOReturnSuccess) [self disconnect];
}

- (void)rfcommChannelData:(IOBluetoothRFCOMMChannel *)channel data:(void *)data length:(size_t)len {
    if (channel != _channel) return;
    [_buffer appendBytes:data length:len];
    while (_buffer.length > 0) {
        const uint8_t *p = _buffer.bytes;
        NSUInteger n = p[0];
        if (_buffer.length < n+1) break;
        if (!_active) {
            if (n != 1 || p[1] != 4) {
                [self disconnect];
                return;
            }
            _active = YES;
        } else if (!n || p[1] < 1 || (p[1] > 3 && !(p[1] == 5 && n == 3) && !(p[1] == 6 && n == 2))) {
            [self disconnect];
            return;
        }
        enqueueHFP([_buffer subdataWithRange:NSMakeRange(1,n)]);
        [_buffer replaceBytesInRange:NSMakeRange(0,n+1) withBytes:NULL length:0];
    }
}
@end

static MiRCHFP *receiver;

void writeHFPMap(void *data, int size) {
    NSData *frame = [NSData dataWithBytes:data length:size];
    dispatch_async(dispatch_get_main_queue(), ^{
        if (!receiver.active || receiver.outgoing) return;
        // Keep the buffer alive until IOBluetooth completes the asynchronous write.
        receiver.outgoing = frame;
        if ([receiver.channel writeAsync:(void *)frame.bytes length:frame.length
                                  refcon:(__bridge void *)frame] != kIOReturnSuccess) {
            [receiver disconnect];
        }
    });
}

int hfpEnabled(void) {
    return [[NSUserDefaults standardUserDefaults] boolForKey:@"UseMiRCHFP"];
}

void runHFP(int enabled) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [receiver.timer invalidate];
        [receiver disconnect];
        receiver = nil;
        if (!enabled) return;
        receiver = [MiRCHFP new];
        receiver.timer = [NSTimer scheduledTimerWithTimeInterval:3 repeats:YES block:^(NSTimer *timer) {
            [receiver poll];
        }];
        [receiver poll];
    });
}

void setHFPEnabled(int enabled) {
    [[NSUserDefaults standardUserDefaults] setBool:enabled forKey:@"UseMiRCHFP"];
    runHFP(enabled);
}
