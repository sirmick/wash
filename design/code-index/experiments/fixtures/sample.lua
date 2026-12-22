local function helper() return 1 end
function caller() return helper() end
