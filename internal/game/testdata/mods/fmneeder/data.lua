local function tech(name, prerequisites)
  return {
    type = "technology", name = name,
    icon = "__base__/graphics/icons/iron-plate.png", icon_size = 64,
    prerequisites = prerequisites,
    unit = {count = 10, ingredients = {{"automation-science-pack", 1}}, time = 10},
  }
end
data:extend({tech("fmneeder-base"), tech("fmneeder-next", {"fmneeder-base"})})
