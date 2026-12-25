"""The SageMaker window export, train, calibration and test windows. Lane S builds it."""

from ceap_jobs.blocks.run import BlockError, Context, Result


def run_export(ctx: Context) -> Result:
    raise BlockError("the SageMaker window export is not built yet in milestone 51")
