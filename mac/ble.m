#import <CoreBluetooth/CoreBluetooth.h>
#import "_cgo_export.h"

static NSString *const preference = @"UseMiRCRelay";
static dispatch_queue_t relayQueue(void) {
    static dispatch_once_t once;
    static dispatch_queue_t queue;
    dispatch_once(&once, ^{ queue = dispatch_queue_create("local.mirc.relay", DISPATCH_QUEUE_SERIAL); });
    return queue;
}

void enqueueHFP(NSData *packet) {
    dispatch_async(relayQueue(), ^{
        relayPacket((void *)packet.bytes, (int)packet.length);
    });
}

@interface MiRCRelay : NSObject <CBCentralManagerDelegate, CBPeripheralDelegate>
@property(strong) CBCentralManager *central;
@property(strong) CBPeripheral *peer;
@property(strong) CBCharacteristic *data;
@property(strong) CBUUID *serviceID;
@property(strong) CBUUID *dataID;
@property BOOL active;
@end

@implementation MiRCRelay

- (instancetype)init {
    if ((self = [super init])) {
        _serviceID = [CBUUID UUIDWithString:@"E6A10001-7B3C-4F5E-9A1D-2C4B6E8F0A12"];
        _dataID = [CBUUID UUIDWithString:@"E6A10002-7B3C-4F5E-9A1D-2C4B6E8F0A12"];
        _central = [[CBCentralManager alloc] initWithDelegate:self queue:relayQueue()];
    }
    return self;
}

// macOS owns the HID connection. Only attach to a relay already connected by
// the system, including when the board powers up after the app.
- (void)findRelay {
    if (_peer || _central.state != CBManagerStatePoweredOn) return;
    _peer = [_central retrieveConnectedPeripheralsWithServices:@[_serviceID]].firstObject;
    if (!_peer) {
        for (CBPeripheral *device in [_central retrieveConnectedPeripheralsWithServices:@[[CBUUID UUIDWithString:@"1812"]]]) {
            if ([device.name isEqualToString:@"MiRC Relay"]) {
                _peer = device;
                break;
            }
        }
    }
    if (_peer) {
        _peer.delegate = self;
        [_central connectPeripheral:_peer options:nil];
    } else {
        [self retry];
    }
}

- (void)retry {
    __weak MiRCRelay *weakSelf = self;
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 3 * NSEC_PER_SEC), relayQueue(), ^{
        [weakSelf findRelay];
    });
}

- (void)disconnect {
    if (_active) relayPacket(NULL, 0);
    _active = NO;
    _peer.delegate = nil;
    if (_central.state == CBManagerStatePoweredOn && _peer) {
        if (_data.isNotifying) [_peer setNotifyValue:NO forCharacteristic:_data];
        [_central cancelPeripheralConnection:_peer];
    }
    _data = nil;
    _peer = nil;
}

- (void)fail:(NSString *)reason {
    relayError((char *)reason.UTF8String);
    [self disconnect];
    [self retry];
}

- (void)centralManagerDidUpdateState:(CBCentralManager *)central {
    if (central.state == CBManagerStatePoweredOn) {
        [self findRelay];
    } else {
        [self disconnect];
        if (central.state == CBManagerStateUnauthorized) relayError("未获得蓝牙权限");
    }
}

- (void)centralManager:(CBCentralManager *)central didConnectPeripheral:(CBPeripheral *)peer {
    if (peer != _peer) return;
    peer.delegate = self;
    [peer discoverServices:nil];
}

- (void)centralManager:(CBCentralManager *)central didFailToConnectPeripheral:(CBPeripheral *)peer error:(NSError *)error {
    if (peer == _peer) [self fail:error.localizedDescription ?: @"连接失败"];
}

- (void)centralManager:(CBCentralManager *)central didDisconnectPeripheral:(CBPeripheral *)peer error:(NSError *)error {
    if (peer != _peer) return;
    [self disconnect];
    [self retry];
}

- (void)peripheral:(CBPeripheral *)peer didDiscoverServices:(NSError *)error {
    if (peer != _peer) return;
    for (CBService *service in peer.services) {
        if ([service.UUID isEqual:_serviceID]) {
            [peer discoverCharacteristics:@[_dataID] forService:service];
            return;
        }
    }
    [self fail:error.localizedDescription ?: @"找不到中继服务"];
}

- (void)peripheral:(CBPeripheral *)peer didDiscoverCharacteristicsForService:(CBService *)service error:(NSError *)error {
    if (peer != _peer) return;
    for (CBCharacteristic *c in service.characteristics) {
        if ([c.UUID isEqual:_dataID] && (c.properties & CBCharacteristicPropertyWrite)) {
            _data = c;
            [peer setNotifyValue:YES forCharacteristic:c];
            return;
        }
    }
    [self fail:error.localizedDescription ?: @"中继不支持按键接管，请更新固件"];
}

- (void)peripheral:(CBPeripheral *)peer didUpdateNotificationStateForCharacteristic:(CBCharacteristic *)c error:(NSError *)error {
    if (c != _data) return;
    if (error || !c.isNotifying) {
        [self fail:error.localizedDescription ?: @"订阅已取消"];
        return;
    }
    uint8_t takeover = 1;
    [peer writeValue:[NSData dataWithBytes:&takeover length:1] forCharacteristic:c type:CBCharacteristicWriteWithResponse];
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 3 * NSEC_PER_SEC), relayQueue(), ^{
        if (self.data == c && !self.active) [self fail:@"接管确认超时，重新订阅"];
    });
}

- (void)peripheral:(CBPeripheral *)peer didWriteValueForCharacteristic:(CBCharacteristic *)c error:(NSError *)error {
    if (c == _data && error) [self fail:error.localizedDescription];
}

- (void)peripheral:(CBPeripheral *)peer didUpdateValueForCharacteristic:(CBCharacteristic *)c error:(NSError *)error {
    if (peer != _peer || ![c.UUID isEqual:_dataID]) return;
    if (error) {
        [self fail:error.localizedDescription];
        return;
    }
    NSData *packet = c.value;
    if (!_active) {
        if (packet.length == 1 && *(const uint8_t *)packet.bytes == 4) {
            _active = YES;
            relayPacket("", 0);
        }
        return;
    }
    if (packet.length) relayPacket((void *)packet.bytes, (int)packet.length);
}
@end

int relayEnabled(void) {
    return [[NSUserDefaults standardUserDefaults] boolForKey:preference];
}

static MiRCRelay *relay;

void writeRelayMap(void *data, int size) {
    NSData *packet = [NSData dataWithBytes:data length:size];
    dispatch_async(relayQueue(), ^{
        if (relay.active) {
            [relay.peer writeValue:packet forCharacteristic:relay.data type:CBCharacteristicWriteWithResponse];
        }
    });
}

void startRelay(void) {
    if (![[NSBundle mainBundle] objectForInfoDictionaryKey:@"NSBluetoothAlwaysUsageDescription"]) {
        relayError("请使用打包的 MiRC Receiver.app");
        return;
    }
    dispatch_async(relayQueue(), ^{
        if (!relay) relay = [MiRCRelay new];
    });
}

void setRelayEnabled(int enabled) {
    [[NSUserDefaults standardUserDefaults] setBool:enabled forKey:preference];
    if (enabled) {
        startRelay();
    } else {
        dispatch_async(relayQueue(), ^{
            [relay disconnect];
            relay = nil;
        });
    }
}
