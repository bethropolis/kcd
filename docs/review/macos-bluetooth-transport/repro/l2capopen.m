// Standalone IOBluetooth L2CAP PSM 1 open reproducer (R2, plan §11).
// No kcd code: plain Objective-C against the IOBluetooth framework.
// Usage: repro <AA:BB:CC:DD:EE:FF> [timeoutSeconds] [--twice] [--no-setdelegate] [--common-modes]
// Exit: 0 = open completed, 3 = timed out waiting, 2 = setup/open error.
#import <Foundation/Foundation.h>
#import <IOBluetooth/IOBluetooth.h>
#import <CoreFoundation/CoreFoundation.h>
#import <stdio.h>
#import <string.h>
#import <stdlib.h>

static volatile int gResult = -1; // 0 ok, 1 openComplete error, 2 closed before open

@interface ReproDelegate : NSObject
@end

@implementation ReproDelegate
- (void)l2capChannelOpenComplete:(IOBluetoothL2CAPChannel *)channel status:(IOReturn)status {
    printf("EVENT openComplete status=0x%08x\n", (unsigned)status);
    fflush(stdout);
    gResult = (status == 0) ? 0 : 1;
    CFRunLoopStop(CFRunLoopGetMain());
}
- (void)l2capChannelClosed:(IOBluetoothL2CAPChannel *)channel {
    printf("EVENT closed\n");
    fflush(stdout);
    if (gResult == -1) {
        gResult = 2;
    }
    CFRunLoopStop(CFRunLoopGetMain());
}
- (void)l2capChannelData:(IOBluetoothL2CAPChannel *)channel data:(void *)data length:(size_t)len {
    printf("EVENT data len=%zu\n", len);
    fflush(stdout);
}
@end

static int pumpUntil(int timeoutSeconds, BOOL commonModes) {
    NSDate *deadline = [NSDate dateWithTimeIntervalSinceNow:timeoutSeconds];
    while (gResult == -1 && [deadline timeIntervalSinceNow] > 0) {
        CFStringRef mode = commonModes ? kCFRunLoopCommonModes : kCFRunLoopDefaultMode;
        CFRunLoopRunInMode(mode, 0.5, true);
        // CFRunLoopStop above ends a run; re-entering after a stop with no
        // sources can return immediately, so loop on the deadline.
        if (gResult != -1) break;
    }
    return gResult;
}

static int openOnce(IOBluetoothDevice *device, id delegate, int timeoutSeconds, BOOL setDelegate, BOOL commonModes) {
    gResult = -1;
    IOBluetoothL2CAPChannel *channel = nil;
    IOReturn st = [device openL2CAPChannelAsync:&channel withPSM:0x0001 delegate:delegate];
    printf("OPEN async status=0x%08x channel=%s\n", (unsigned)st, channel ? "non-nil" : "nil");
    fflush(stdout);
    if (st != 0 || channel == nil) {
        return 2;
    }
    if (setDelegate) {
        IOReturn ds = [channel setDelegate:delegate];
        printf("OPEN setDelegate status=0x%08x\n", (unsigned)ds);
        fflush(stdout);
    }
    int r = pumpUntil(timeoutSeconds, commonModes);
    if (r == 0) {
        printf("RESULT open-ok\n");
        [channel closeChannel];
        gResult = -1;
        pumpUntil(2, commonModes);
        return 0;
    }
    if (r == -1) {
        printf("RESULT timeout\n");
        return 3;
    }
    printf("RESULT open-failed r=%d\n", r);
    return 2;
}

int main(int argc, const char *argv[]) {
    if (argc < 2) {
        fprintf(stderr, "usage: repro <addr> [timeout] [--twice] [--no-setdelegate] [--common-modes]\n");
        return 2;
    }
    NSString *addr = [NSString stringWithUTF8String:argv[1]];
    int timeout = 15;
    BOOL twice = NO, setDelegate = YES, commonModes = NO, cycleACL = NO;
    double aclSleep = 3;
    for (int i = 2; i < argc; i++) {
        if (strcmp(argv[i], "--twice") == 0) twice = YES;
        else if (strcmp(argv[i], "--no-setdelegate") == 0) setDelegate = NO;
        else if (strcmp(argv[i], "--common-modes") == 0) commonModes = YES;
        else if (strcmp(argv[i], "--cycle-acl") == 0) cycleACL = YES;
        else if (strncmp(argv[i], "--acl-sleep=", 12) == 0) aclSleep = atof(argv[i] + 12);
        else timeout = atoi(argv[i]);
    }

    @autoreleasepool {
        static ReproDelegate *delegate = nil;
        delegate = [[ReproDelegate alloc] init];

        IOBluetoothDevice *device = [IOBluetoothDevice deviceWithAddressString:addr];
        if (device == nil) {
            printf("SETUP device=nil\n");
            return 2;
        }
        printf("SETUP paired=%d connected=%d\n", [device isPaired], [device isConnected]);
        fflush(stdout);
        if (cycleACL && [device isConnected]) {
            IOReturn st = [device closeConnection];
            printf("SETUP closeConnection status=0x%08x connected=%d\n", (unsigned)st, [device isConnected]);
            fflush(stdout);
            [NSThread sleepForTimeInterval:aclSleep];
        }
        if (![device isConnected]) {
            IOReturn st = [device openConnection:nil withPageTimeout:16000 authenticationRequired:NO];
            printf("SETUP openConnection status=0x%08x connected=%d\n", (unsigned)st, [device isConnected]);
            fflush(stdout);
        }

        int rc = openOnce(device, delegate, timeout, setDelegate, commonModes);
        if (rc == 0 && twice) {
            printf("TWICE second open in same process\n");
            fflush(stdout);
            rc = openOnce(device, delegate, timeout, setDelegate, commonModes);
        }
        printf("EXIT %d\n", rc);
        fflush(stdout);
        return rc;
    }
}
