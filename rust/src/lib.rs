#![doc = include_str!("../README.md")]

mod connection;
mod failure;
mod page;
mod reese84;
mod rules;
mod sensor;
mod tamago;
mod utmvc;
mod visit;

pub use failure::Failure;
pub use reese84::{Reese84Answer, Reese84Request};
pub use sensor::{SensorAnswer, SensorRequest};
pub use tamago::{Settings, Tamago, Usage};
pub use utmvc::{UtmvcAnswer, UtmvcRequest};
pub use visit::{SiteAnswer, Step, ThenFetch, Visit, VisitRequest};
