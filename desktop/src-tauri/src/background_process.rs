use std::io;
use std::process::Command;
use std::sync::{
    atomic::{AtomicBool, Ordering},
    Arc,
};

/// A local service that outlives the desktop. While the desktop remains open,
/// a waiter reaps services that exit and lets a later request start them again.
pub(crate) struct BackgroundProcess {
    running: Arc<AtomicBool>,
}

impl BackgroundProcess {
    pub(crate) fn spawn(command: &mut Command) -> io::Result<Self> {
        #[cfg(unix)]
        {
            use std::os::unix::process::CommandExt;
            command.process_group(0);
        }
        #[cfg(windows)]
        {
            use std::os::windows::process::CommandExt;
            const DETACHED_PROCESS: u32 = 0x00000008;
            const CREATE_NEW_PROCESS_GROUP: u32 = 0x00000200;
            command.creation_flags(DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP);
        }

        let mut child = command.spawn()?;
        let running = Arc::new(AtomicBool::new(true));
        let waiter = running.clone();
        std::thread::spawn(move || {
            let _ = child.wait();
            waiter.store(false, Ordering::Release);
        });
        Ok(Self { running })
    }

    pub(crate) fn is_running(&self) -> bool {
        self.running.load(Ordering::Acquire)
    }
}
