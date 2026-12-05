#import <AppKit/AppKit.h>

extern void mdshNewFileIn(char *dir);

// MdshFinderService answers the New mdsh Shell service, the message
// newMarkdownFile that Info.plist's NSServices names. Finder puts the
// URLs of the items right-clicked on the pasteboard; the first one
// names the folder (a file stands for the folder it is in).
@interface MdshFinderService : NSObject
@end

@implementation MdshFinderService
- (void)newMarkdownFile:(NSPasteboard *)pboard userData:(NSString *)userData error:(NSString **)error {
	NSArray<NSURL *> *urls = [pboard readObjectsForClasses:@[[NSURL class]]
	                                               options:@{NSPasteboardURLReadingFileURLsOnlyKey: @YES}];
	if (urls.count == 0) {
		if (error) {
			*error = @"New mdsh Shell needs a folder or a file in Finder.";
		}
		return;
	}
	mdshNewFileIn((char *)urls[0].fileSystemRepresentation);
}
@end

void mdshRegisterFinderService(void) {
	void (^set)(void) = ^{
		static MdshFinderService *service;
		if (service == nil) {
			service = [MdshFinderService new];
		}
		// Wails makes NSApp only inside app.Run, after this runs, so
		// make the shared app here; Wails gets the same one later.
		[[NSApplication sharedApplication] setServicesProvider:service];
		// Picks up the service from a newly installed or moved app
		// without waiting for the next login.
		NSUpdateDynamicServices();
	};
	if ([NSThread isMainThread]) {
		set();
	} else {
		dispatch_async(dispatch_get_main_queue(), set);
	}
}
